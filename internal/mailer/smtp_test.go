package mailer

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/mail"
	"net/smtp"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestBuildRaw_inlinePhotos(t *testing.T) {
	const cid = "photo@calnode"
	photo := []byte{0x89, 'P', 'N', 'G', '\r', '\n'}
	text := strings.Repeat("Please confirm your café booking. ", 80)
	html := `<p>` + text + `</p><img src="cid:` + cid + `" alt="Group photo">`
	for _, tc := range []struct {
		name    string
		withICS bool
	}{
		{name: "photo only"},
		{name: "photo and ordinary attachment", withICS: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			attachments := []Attachment{{
				Filename: "photo.png", ContentType: "image/png", Content: photo, ContentID: cid,
			}}
			if tc.withICS {
				attachments = append(attachments, icsAttachment(testBookingData(), "REQUEST"))
			}
			raw := mustBuildRaw(t, smtpForTest(), Message{
				To: []string{"guest@example.com"}, Subject: "Please confirm",
				Text: text, HTML: html, Attachments: attachments,
			})
			for _, line := range bytes.Split(raw, []byte("\r\n")) {
				if len(line) > 998 {
					t.Fatalf("SMTP line is %d bytes; want no more than 998", len(line))
				}
			}
			msg, err := mail.ReadMessage(bytes.NewReader(raw))
			if err != nil {
				t.Fatal(err)
			}
			bodyType, body := msg.Header.Get("Content-Type"), msg.Body
			var mixed *multipart.Reader
			if tc.withICS {
				mixed = readMultipart(t, body, bodyType, "multipart/mixed")
				part := nextMIMEPart(t, mixed)
				bodyType, body = part.Header.Get("Content-Type"), part
			}

			alternative := readMultipart(t, body, bodyType, "multipart/alternative")
			plain := nextMIMEPart(t, alternative)
			if got := plain.Header.Get("Content-Type"); !strings.HasPrefix(got, "text/plain") {
				t.Errorf("first alternative content type = %q, want text/plain", got)
			}
			if got := readMIMEPart(t, plain); got != text {
				t.Error("plain-text alternative did not round-trip")
			}

			rich := nextMIMEPart(t, alternative)
			related := readMultipart(t, rich, rich.Header.Get("Content-Type"), "multipart/related")
			htmlPart := nextMIMEPart(t, related)
			if got := htmlPart.Header.Get("Content-Type"); !strings.HasPrefix(got, "text/html") {
				t.Errorf("related root content type = %q, want text/html", got)
			}
			if got := readMIMEPart(t, htmlPart); got != html {
				t.Error("HTML alternative did not round-trip")
			}
			img := nextMIMEPart(t, related)
			if got := img.Header.Get("Content-ID"); got != "<"+cid+">" {
				t.Errorf("image Content-ID = %q, want <%s>", got, cid)
			}
			if got := img.Header.Get("Content-Disposition"); got != `inline; filename="photo.png"` {
				t.Errorf("image disposition = %q", got)
			}
			if img.Header.Get("Content-Type") != "image/png" || img.Header.Get("Content-Transfer-Encoding") != "base64" {
				t.Errorf("image headers = %v", img.Header)
			}
			decoded, err := base64.StdEncoding.DecodeString(readMIMEPart(t, img))
			if err != nil || !bytes.Equal(decoded, photo) {
				t.Errorf("image part did not round-trip: %v", err)
			}
			if _, err := related.NextPart(); err != io.EOF {
				t.Errorf("after the inline image got %v, want end of related parts", err)
			}
			if _, err := alternative.NextPart(); err != io.EOF {
				t.Errorf("after the related part got %v, want end of alternatives", err)
			}
			if mixed != nil {
				calendar := nextMIMEPart(t, mixed)
				if got := calendar.Header.Get("Content-Type"); got != "text/calendar; charset=utf-8; method=REQUEST" {
					t.Errorf("calendar content type = %q", got)
				}
				if got := calendar.Header.Get("Content-Disposition"); got != `attachment; filename="invite.ics"` {
					t.Errorf("calendar disposition = %q", got)
				}
			}
		})
	}
}

func readMultipart(t *testing.T, body io.Reader, contentType, wantType string) *multipart.Reader {
	t.Helper()
	mediaType, params, err := mime.ParseMediaType(contentType)
	if err != nil || mediaType != wantType || params["boundary"] == "" {
		t.Fatalf("content type = %q, want %s with a boundary", contentType, wantType)
	}
	return multipart.NewReader(body, params["boundary"])
}

func nextMIMEPart(t *testing.T, reader *multipart.Reader) *multipart.Part {
	t.Helper()
	part, err := reader.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	return part
}

func readMIMEPart(t *testing.T, part *multipart.Part) string {
	t.Helper()
	data, err := io.ReadAll(part)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestBuildRaw_rejectsInlineContentIDHeaderInjection(t *testing.T) {
	raw, err := smtpForTest().buildRaw(Message{
		To: []string{"guest@example.com"}, Subject: "Please confirm", Text: "fallback", HTML: "<img>",
		Attachments: []Attachment{{Filename: "photo.png", ContentType: "image/png", ContentID: "photo@calnode>\r\nBcc: unwanted@example.com"}},
	})
	if err == nil || raw != nil {
		t.Fatal("SMTP builder accepted an inline content ID containing a header delimiter")
	}
}

func TestSMTPAuthForMethods(t *testing.T) {
	s := &SMTP{host: "smtp.office365.com", username: "user@example.com", password: "secret"}

	// Office 365 advertises LOGIN and XOAUTH2, but not PLAIN.
	auth, err := s.authForMethods("LOGIN XOAUTH2")
	if err != nil {
		t.Fatalf("select LOGIN: %v", err)
	}
	if _, ok := auth.(*loginAuth); !ok {
		t.Fatalf("AUTH LOGIN XOAUTH2 selected %T; want AUTH LOGIN", auth)
	}

	// Prefer the existing mechanism when a server supports both.
	auth, err = s.authForMethods("LOGIN PLAIN")
	if err != nil {
		t.Fatalf("select PLAIN: %v", err)
	}
	if auth == nil {
		t.Fatal("AUTH LOGIN PLAIN selected no authentication mechanism; want PLAIN")
	}
	mechanism, _, err := auth.Start(&smtp.ServerInfo{Name: s.host, TLS: true})
	if err != nil || mechanism != "PLAIN" {
		t.Fatalf("AUTH LOGIN PLAIN selected %q (error: %v); want PLAIN", mechanism, err)
	}
	if _, err := s.authForMethods("XOAUTH2"); err == nil {
		t.Fatal("XOAUTH2-only server should reject unsupported password authentication")
	}
}

func TestLoginAuthRequiresTLSAndAnswersChallenges(t *testing.T) {
	auth := &loginAuth{username: "user@example.com", password: "secret"}
	if _, _, err := auth.Start(&smtp.ServerInfo{TLS: false}); err == nil {
		t.Fatal("AUTH LOGIN accepted an unencrypted connection")
	}
	mechanism, initial, err := auth.Start(&smtp.ServerInfo{TLS: true})
	if err != nil || mechanism != "LOGIN" || initial != nil {
		t.Fatalf("Start = %q, %q, %v; want LOGIN and no initial response", mechanism, initial, err)
	}
	for _, want := range []string{"user@example.com", "secret"} {
		response, err := auth.Next(nil, true)
		if err != nil || string(response) != want {
			t.Fatalf("challenge response = %q, %v; want %q", response, err, want)
		}
	}
	if _, err := auth.Next(nil, true); err == nil {
		t.Fatal("AUTH LOGIN accepted a third challenge")
	}
	if response, err := auth.Next(nil, false); err != nil || response != nil {
		t.Fatalf("completed exchange = %q, %v; want no response", response, err)
	}
}

// A server that accepts the TCP connection but never writes the initial SMTP greeting
// reproduces the exact class of hang this test guards against: a port/TLS-mode mismatch
// (e.g. STARTTLS spoken to an implicit-TLS port) or an unresponsive server, where the
// connection succeeds but the conversation never progresses. Before defaultSMTPTimeout was
// added, Send had no deadline past the initial dial and would block here forever.
func TestSMTP_Send_timesOutOnUnresponsiveServer(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { ln.Close() }) //nolint:errcheck

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		// Accept the connection and hold it open — no greeting, no response, ever.
		<-t.Context().Done()
		conn.Close() //nolint:errcheck
	}()

	host, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatalf("split addr: %v", err)
	}

	s := NewSMTP(host, port, "", "", "", "", false, false, "from@test.local", "Test")

	// A short ctx deadline, not defaultSMTPTimeout's 30s, keeps this test fast — Send picks
	// whichever deadline is earlier, so this proves ctx is actually honoured end-to-end, not
	// just at the dial step.
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()

	start := time.Now()
	err = s.Send(ctx, Message{To: []string{"to@test.local"}, Subject: "test", Text: "body"})
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("Send succeeded against an unresponsive server; want a timeout error")
	}
	if elapsed > 5*time.Second {
		t.Errorf("Send took %v to fail; want it bounded by the ctx deadline (300ms), not hanging", elapsed)
	}
}

// A deadline is set even when ctx carries none of its own — defaultSMTPTimeout is the
// fallback, not an optional extra.
func TestSMTP_Send_appliesDefaultTimeoutWithNoCtxDeadline(t *testing.T) {
	orig := defaultSMTPTimeout
	defaultSMTPTimeout = 300 * time.Millisecond
	t.Cleanup(func() { defaultSMTPTimeout = orig })

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { ln.Close() }) //nolint:errcheck

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		<-t.Context().Done()
		conn.Close() //nolint:errcheck
	}()

	host, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatalf("split addr: %v", err)
	}

	s := NewSMTP(host, port, "", "", "", "", false, false, "from@test.local", "Test")

	start := time.Now()
	// No deadline on this ctx at all — must still fall back to defaultSMTPTimeout.
	err = s.Send(context.Background(), Message{To: []string{"to@test.local"}, Subject: "test", Text: "body"})
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("Send succeeded against an unresponsive server; want a timeout error")
	}
	if elapsed > 5*time.Second {
		t.Errorf("Send took %v to fail; want it bounded by defaultSMTPTimeout (300ms), not hanging", elapsed)
	}
}

// TestSMTP_Send_invalidRecipientNeverDials is the half a buildRaw unit test cannot show:
// the refusal has to happen before a connection is opened, not after.
//
// The address below is stopped today by net/smtp too — Client.Rcpt runs validateLine and
// rejects any CR or LF, so the exchange would abort at RCPT TO before DATA. That is
// incidental protection living one call away in the standard library, it covers only this
// transport, and it costs a dial, an EHLO and an AUTH first. The listener here accepts and
// counts connections, so a regression that moves the check back after the dial fails loudly.
func TestSMTP_Send_invalidRecipientNeverDials(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { ln.Close() }) //nolint:errcheck

	var accepted atomic.Int32
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			accepted.Add(1)
			conn.Close() //nolint:errcheck
		}
	}()

	host, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatalf("split addr: %v", err)
	}
	s := NewSMTP(host, port, "", "", "", "", false, false, "from@test.local", "Test")

	err = s.Send(context.Background(), Message{
		To:      []string{"a@b.example\r\nBcc: attacker@example.com"},
		Subject: "test",
		Text:    "body",
	})
	if !errors.Is(err, ErrInvalidRecipient) {
		t.Fatalf("Send error = %v; want ErrInvalidRecipient", err)
	}
	if n := accepted.Load(); n != 0 {
		t.Errorf("Send opened %d connection(s) before refusing the recipient; want 0", n)
	}
}
