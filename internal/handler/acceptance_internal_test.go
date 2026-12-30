package handler

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/calnode/calnode/internal/booking"
	"github.com/calnode/calnode/internal/calendar"
	"github.com/calnode/calnode/internal/mailer"
	"github.com/calnode/calnode/internal/webhook"
	"github.com/calnode/calnode/internal/worker"
)

// answeringProvider is inviteProvider plus a readable guest answer, as Google has.
type answeringProvider struct {
	*inviteProvider
	provider  string
	answer    string
	byHost    map[string]calendar.GuestInvite
	title     string
	eventURL  string
	err       error
	cancelled []string
	asked     []string
	hang      bool   // never answers, like a stalled provider
	onAsk     func() // runs while the calendar is being asked
}

func (p *answeringProvider) Name() string {
	if p.provider != "" {
		return p.provider
	}
	return p.inviteProvider.Name()
}

func (p *answeringProvider) GuestInvite(ctx context.Context, userID, _, _, guest string) (calendar.GuestInvite, error) {
	p.asked = append(p.asked, guest)
	if p.onAsk != nil {
		p.onAsk()
	}
	if p.hang {
		<-ctx.Done()
		return calendar.GuestInvite{}, ctx.Err()
	}
	if invite, ok := p.byHost[userID]; ok {
		return invite, p.err
	}
	return calendar.GuestInvite{Response: p.answer, Title: p.title, EventURL: p.eventURL}, p.err
}

func (p *answeringProvider) CancelEvent(_ context.Context, _, _, eventID string) error {
	p.cancelled = append(p.cancelled, eventID)
	return nil
}

type acceptanceFixture struct {
	*inviteFixture
	t         *testing.T
	guest     *answeringProvider
	bookingID string
}

// Two nudges (30 min, then 3 h), then cancel 3 h later; night hours off so that tests do not
// depend on when they run.
const acceptanceOn = `{"acceptance_enabled":true,"acceptance_daytime_only":false}`

// newAcceptanceFixture books an event type set up with patch, through the public endpoint.
func newAcceptanceFixture(t *testing.T, delivery, patch string) *acceptanceFixture {
	t.Helper()
	f := &acceptanceFixture{inviteFixture: newInviteFixture(t, true), t: t}
	f.guest = &answeringProvider{inviteProvider: f.cal, answer: calendar.GuestNeedsAction}
	svc := calendar.NewService(f.h.db)
	svc.Register(f.guest)
	f.h.SetCalendar(svc)
	if rec := f.createEventType(t, "intro", delivery); rec.Code != http.StatusCreated {
		t.Fatalf("create event type: %d — %s", rec.Code, rec.Body.String())
	}
	f.patch(patch, http.StatusOK)
	f.bookingID, _ = f.book(t, "intro")
	return f
}

func (f *acceptanceFixture) patch(body string, want int) string {
	f.t.Helper()
	rec := f.do(f.t, f.h.PatchEventType, http.MethodPatch, "/v1/event-types/intro", body)
	if rec.Code != want {
		f.t.Fatalf("patch %s: %d — %s; want %d", body, rec.Code, rec.Body.String(), want)
	}
	return rec.Body.String()
}

// next returns the queued step and when it runs; ok is false when the chain has ended.
func (f *acceptanceFixture) next() (job acceptanceJob, in time.Duration, ok bool) {
	f.t.Helper()
	rows, err := f.h.db.Query(`SELECT payload, run_at FROM jobs WHERE type = ? AND status = 'pending'`, acceptanceJobType)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	n := 0
	for ; rows.Next(); n++ {
		var payload, runAt string
		if err := rows.Scan(&payload, &runAt); err != nil {
			f.t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(payload), &job); err != nil {
			f.t.Fatal(err)
		}
		at, _ := time.Parse(time.RFC3339, runAt)
		in = time.Until(at)
	}
	if n > 1 {
		f.t.Fatalf("%d acceptance jobs queued; want at most one", n)
	}
	return job, in, n == 1
}

// step makes the queued step due and runs it through the real worker.
func (f *acceptanceFixture) step() {
	f.t.Helper()
	if _, _, ok := f.next(); !ok {
		f.t.Fatal("no acceptance step queued")
	}
	if _, err := f.h.db.Exec(`UPDATE jobs SET run_at = '2020-01-01T00:00:00Z' WHERE type = ? AND status = 'pending'`, acceptanceJobType); err != nil {
		f.t.Fatal(err)
	}
	svc := f.h.webhookSvc
	if svc == nil {
		var err error
		if svc, err = webhook.New(f.h.db, ""); err != nil {
			f.t.Fatal(err)
		}
	}
	w := worker.New(f.h.db, svc, slog.Default())
	w.RegisterHandler(acceptanceJobType, f.h.JobAcceptanceCheck)
	w.Poll(context.Background())
	var failed int
	if err := f.h.db.QueryRow(`SELECT COUNT(*) FROM jobs WHERE type = ? AND last_error IS NOT NULL`, acceptanceJobType).Scan(&failed); err != nil || failed > 0 {
		f.t.Fatalf("acceptance job failed (%d, %v)", failed, err)
	}
}

func (f *acceptanceFixture) wantNext(step int, in time.Duration) {
	f.t.Helper()
	job, got, ok := f.next()
	if !ok || job.Step != step || got < in-time.Minute || got > in+time.Minute {
		f.t.Fatalf("next step = %+v in %v (queued %v); want step %d in %v", job, got, ok, step, in)
	}
}

func (f *acceptanceFixture) wantEnded() {
	f.t.Helper()
	if job, _, ok := f.next(); ok {
		f.t.Fatalf("chain goes on with %+v; want it ended", job)
	}
}

func (f *acceptanceFixture) wantStatus(want string) {
	f.t.Helper()
	b, err := f.h.bookingSvc.Get(context.Background(), f.bookingID)
	if err != nil || b.Status != want {
		f.t.Fatalf("booking status = %v (%v); want %s", b, err, want)
	}
}

// bookerMail returns what the booker received after the confirmation.
func (f *acceptanceFixture) bookerMail() []mailer.Message {
	f.mail.mu.Lock()
	defer f.mail.mu.Unlock()
	var out []mailer.Message
	for _, m := range f.mail.msgs {
		if m.To[0] == inviteBookerEmail {
			out = append(out, m)
		}
	}
	return out[1:]
}

func (f *acceptanceFixture) wantBookerMail(n int) []mailer.Message {
	f.t.Helper()
	got := f.bookerMail()
	if len(got) != n {
		f.t.Fatalf("booker got %d emails after the confirmation; want %d: %+v", len(got), n, got)
	}
	return got
}

const cancelNotice = "will be cancelled automatically"

func TestAcceptance_nudgesThenCancels(t *testing.T) {
	f := newAcceptanceFixture(t, booking.InviteByCalendar, acceptanceOn)
	f.wantNext(0, 30*time.Minute)

	f.step()
	first := f.wantBookerMail(1)[0]
	if first.Subject != "Please confirm: Intro" || !strings.Contains(first.Text, "accept the calendar invite") ||
		!strings.Contains(first.Text, "https://book.team.example/manage/") {
		t.Errorf("first nudge = %q\n%s", first.Subject, first.Text)
	}
	if strings.Contains(first.Text, cancelNotice) {
		t.Error("the first of two nudges announces a cancellation that is not next")
	}
	if f.guest.asked[0] != inviteBookerEmail {
		t.Errorf("asked the calendar about %q", f.guest.asked[0])
	}
	f.wantNext(1, 3*time.Hour)

	f.step()
	second := f.wantBookerMail(2)[1]
	if !strings.Contains(second.Text, cancelNotice) || !strings.Contains(second.HTML, cancelNotice) {
		t.Errorf("last nudge does not say the booking will be cancelled:\n%s", second.Text)
	}
	f.wantNext(2, 3*time.Hour)
	f.wantStatus("confirmed")

	f.step()
	f.wantStatus("cancelled")
	f.wantEnded()
	if mail := f.wantBookerMail(3)[2]; !strings.Contains(mail.Text, "The invite was not accepted in time.") {
		t.Errorf("cancellation email gives no reason:\n%s", mail.Text)
	}
	if len(f.guest.cancelled) != 1 {
		t.Errorf("calendar events cancelled: %v; want the host's one", f.guest.cancelled)
	}
}

func TestAcceptance_acceptedInCalendarStops(t *testing.T) {
	f := newAcceptanceFixture(t, booking.InviteByCalendar, acceptanceOn)
	f.guest.answer = calendar.GuestAccepted
	f.step()
	f.wantBookerMail(0)
	f.wantEnded()
	f.wantStatus("confirmed")
	if got := f.rsvpStatus(t, f.bookingID); got != "accepted" {
		t.Errorf("rsvp_status = %q; want accepted, so the bookings page shows it", got)
	}
}

func TestAcceptance_nudgeShowsExistingEventAndWorkingConfirmation(t *testing.T) {
	f := newAcceptanceFixture(t, booking.InviteByCalendar,
		`{"acceptance_enabled":true,"acceptance_daytime_only":false,"location_type":"in_person","location_value":"Main office"}`)
	f.h.SetPublicBaseURL("https://public.team.example/")
	f.guest.title = "Strategy call with Guest"
	f.guest.eventURL = "https://calendar.google.com/calendar/event?eid=unique-event"
	avatarPath := f.uploadHostAvatar()
	if _, err := f.h.db.Exec(`UPDATE server_settings SET logo_url = '/branding/logo?v=123', banner_url = '/branding/banner?v=456' WHERE id = 1`); err != nil {
		t.Fatal(err)
	}

	f.step()
	m := f.wantBookerMail(1)[0]
	for _, want := range []string{f.guest.title, f.guest.eventURL, "Jeroen Host", "Main office", "UTC"} {
		if !strings.Contains(m.Text, want) || !strings.Contains(m.HTML, want) {
			t.Errorf("nudge missing %q in text or HTML", want)
		}
	}
	for _, want := range []string{
		`src="https://public.team.example` + avatarPath + `"`,
		`src="https://public.team.example/branding/logo?v=123"`,
		`src="https://public.team.example/branding/banner?v=456"`,
		`href="` + f.guest.eventURL + `"`,
	} {
		if !strings.Contains(m.HTML, want) {
			t.Errorf("nudge HTML missing %s", want)
		}
	}
	req := httptest.NewRequest(http.MethodGet, avatarPath, nil)
	req.SetPathValue("userID", strings.TrimPrefix(avatarPath, "/avatars/"))
	photo := httptest.NewRecorder()
	f.h.ServeAvatar(photo, req)
	if photo.Code != http.StatusOK || photo.Header().Get("Content-Type") != "image/jpeg" {
		t.Errorf("avatar route returned %d with content type %q", photo.Code, photo.Header().Get("Content-Type"))
	}
	_, after, found := strings.Cut(m.Text, "https://public.team.example/manage/")
	token, _, _ := strings.Cut(after, "\n")
	if !found || !strings.Contains(f.managePage(token), `id="accept-btn"`) {
		t.Fatal("confirmation link did not open this booking's acceptance page")
	}
	if rec := f.accept(token); rec.Code != http.StatusOK {
		t.Fatalf("confirm: %d — %s", rec.Code, rec.Body.String())
	}
	f.step()
	f.wantBookerMail(1)
	f.wantEnded()
}

func TestAcceptance_offByDefault(t *testing.T) {
	f := newAcceptanceFixture(t, booking.InviteByCalendar, `{}`)
	f.wantEnded()
}

func TestAcceptance_switchedOffMidway(t *testing.T) {
	f := newAcceptanceFixture(t, booking.InviteByCalendar, acceptanceOn)
	f.patch(`{"acceptance_enabled":false}`, http.StatusOK)
	f.step()
	f.wantBookerMail(0)
	f.wantEnded()
}

func TestAcceptance_cancelSwitchedOffBeforeFinal(t *testing.T) {
	f := newAcceptanceFixture(t, booking.InviteByCalendar, acceptanceOn)
	f.step()
	f.step()
	f.patch(`{"acceptance_cancel_after_minutes":0}`, http.StatusOK)
	f.step()
	f.wantStatus("confirmed")
}

// Declining is an answer: no more "please accept", but the slot is freed at the end.
func TestAcceptance_declined(t *testing.T) {
	f := newAcceptanceFixture(t, booking.InviteByCalendar, acceptanceOn)
	f.guest.answer = calendar.GuestDeclined
	f.step()
	f.step()
	f.wantBookerMail(0)
	f.wantStatus("confirmed")
	f.step()
	f.wantStatus("cancelled")
}

// The cases where the booking must survive although nobody was seen accepting.
func TestAcceptance_neverCancelledWhen(t *testing.T) {
	soon := func(f *acceptanceFixture, in time.Duration) {
		start := time.Now().UTC().Add(in).Truncate(time.Second)
		if _, err := f.h.db.Exec(`UPDATE bookings SET start_at = ?, end_at = ? WHERE id = ?`,
			start.Format(time.RFC3339Nano), start.Add(30*time.Minute).Format(time.RFC3339Nano), f.bookingID); err != nil {
			f.t.Fatal(err)
		}
		if _, err := f.h.db.Exec(`UPDATE jobs SET payload = json_set(payload, '$.start_at', ?) WHERE type = ?`,
			start.Format(time.RFC3339), acceptanceJobType); err != nil {
			f.t.Fatal(err)
		}
	}
	for name, tc := range map[string]struct {
		delivery string
		setup    func(*acceptanceFixture)
	}{
		"the guest is not on the event":       {booking.InviteByCalendar, func(f *acceptanceFixture) { f.guest.answer = "" }},
		"the integration sends the invite":    {booking.InviteByNone, nil},
		"RSVP replies are not tracked":        {booking.InviteByCalnode, nil},
		"the booking is paid":                 {booking.InviteByCalendar, func(f *acceptanceFixture) { _, _ = f.h.db.Exec(`UPDATE bookings SET payment_status = 'paid'`) }},
		"the final check would be too late":   {booking.InviteByCalendar, func(f *acceptanceFixture) { soon(f, 3*time.Hour+50*time.Minute) }},
		"the call starts before another step": {booking.InviteByCalendar, func(f *acceptanceFixture) { soon(f, 2*time.Hour) }},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAcceptanceFixture(t, tc.delivery, acceptanceOn)
			if tc.setup != nil {
				tc.setup(f)
			}
			steps := 0
			for {
				if _, _, ok := f.next(); !ok {
					break
				}
				f.step()
				steps++
			}
			f.wantStatus("confirmed")
			mail := f.bookerMail()
			if steps == 0 || steps > 2 || len(mail) != steps {
				t.Errorf("%d steps, %d nudges; want one nudge per step and at most two", steps, len(mail))
			}
			for _, m := range mail {
				if strings.Contains(m.Text, cancelNotice) {
					t.Error("a nudge announces a cancellation that will not happen")
				}
			}
		})
	}
}

// The event disappears from the calendar between the last nudge and the final check, so
// there is no longer an answer to go by.
func TestAcceptance_answerGoneAtFinal(t *testing.T) {
	f := newAcceptanceFixture(t, booking.InviteByCalendar, acceptanceOn)
	f.step()
	f.step()
	f.guest.answer = ""
	f.step()
	f.wantStatus("confirmed")
	f.wantEnded()
}

// Removing a nudge turns the queued step into the final one, but the guest was never told
// that the booking would be cancelled.
func TestAcceptance_scheduleShortenedMidway(t *testing.T) {
	f := newAcceptanceFixture(t, booking.InviteByCalendar, acceptanceOn)
	f.step()
	f.patch(`{"acceptance_nudge_minutes":[30]}`, http.StatusOK)
	f.step()
	f.wantStatus("confirmed")
	f.wantEnded()
}

// When the answer cannot be read, accepting in the calendar would go unseen, so only the
// button is offered.
func TestAcceptance_unreadableOffersOnlyTheButton(t *testing.T) {
	f := newAcceptanceFixture(t, booking.InviteByNone, acceptanceOn)
	f.step()
	if m := f.wantBookerMail(1)[0]; strings.Contains(m.Text, "calendar invite") ||
		strings.Contains(m.HTML, "Open calendar event") || !strings.Contains(m.Text, "Yes, I'll be there") ||
		!strings.Contains(m.Text, "https://book.team.example/manage/") {
		t.Errorf("nudge:\n%s", m.Text)
	}
}

// A calendar outage says nothing about the guest: put the step off, do not act on it.
func TestAcceptance_calendarErrorPutsStepOff(t *testing.T) {
	f := newAcceptanceFixture(t, booking.InviteByCalendar, acceptanceOn)
	f.step()
	f.step()
	f.guest.err = errors.New("google is down")
	f.step()
	f.wantStatus("confirmed")
	f.wantNext(2, 5*time.Minute)
	f.step()
	f.wantNext(2, 10*time.Minute)

	f.guest.err = nil
	f.step()
	f.wantStatus("cancelled")

	g := newAcceptanceFixture(t, booking.InviteByCalendar, acceptanceOn)
	g.guest.err = errors.New("token revoked")
	for i := 0; i <= acceptanceMaxTries; i++ {
		g.step()
	}
	g.wantEnded()
	g.wantStatus("confirmed")
}

// A provider that never answers must not hold the job queue, nor lose the step.
func TestAcceptance_stalledCalendar(t *testing.T) {
	prev := acceptanceAskTimeout
	acceptanceAskTimeout = 50 * time.Millisecond
	t.Cleanup(func() { acceptanceAskTimeout = prev })
	f := newAcceptanceFixture(t, booking.InviteByCalendar, acceptanceOn)
	f.guest.hang = true
	began := time.Now()
	f.step()
	if took := time.Since(began); took > 5*time.Second {
		t.Errorf("the step held the queue for %v", took)
	}
	f.wantNext(0, 5*time.Minute)

	// Even with the job's own time used up, the retry is saved.
	spent, cancel := context.WithCancel(context.Background())
	cancel()
	if err := f.h.retryAcceptance(spent, acceptanceJob{BookingID: "other"}); err != nil {
		t.Errorf("retry after the deadline: %v", err)
	}
}

// The booker presses "Yes, I'll be there" while the final check is asking the calendar.
func TestAcceptance_lastSecondYesWins(t *testing.T) {
	f := newAcceptanceFixture(t, booking.InviteByCalendar, acceptanceOn)
	f.step()
	f.step()
	f.guest.answer = calendar.GuestTentative
	f.guest.onAsk = func() {
		if rec := f.accept(f.token()); rec.Code != http.StatusOK {
			t.Errorf("accept: %d — %s", rec.Code, rec.Body.String())
		}
	}
	f.step()
	f.wantStatus("confirmed")
	if got := f.rsvpStatus(t, f.bookingID); got != "accepted" {
		t.Errorf("rsvp_status = %q; the calendar's older answer overwrote the booker's yes", got)
	}
}

func (f *acceptanceFixture) token() string {
	f.t.Helper()
	tok, err := f.h.bookingSvc.IssueManageToken(context.Background(), f.bookingID)
	if err != nil {
		f.t.Fatal(err)
	}
	return tok
}

func (f *acceptanceFixture) accept(token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/manage/"+token+"/accept", nil)
	req.SetPathValue("token", token)
	rec := httptest.NewRecorder()
	f.h.AcceptByToken(rec, req)
	return rec
}

func (f *acceptanceFixture) managePage(token string) string {
	req := httptest.NewRequest(http.MethodGet, "/manage/"+token, nil)
	req.SetPathValue("token", token)
	rec := httptest.NewRecorder()
	f.h.ManagePage(rec, req)
	return rec.Body.String()
}

func TestAcceptance_managePageButton(t *testing.T) {
	const button = `id="accept-btn"`
	f := newAcceptanceFixture(t, booking.InviteByCalendar, acceptanceOn)
	tok := f.token()

	// Opening the page must not count as a yes: mail scanners open every link.
	if page := f.managePage(tok); !strings.Contains(page, button) {
		t.Error("manage page has no accept button")
	}
	if got := f.rsvpStatus(t, f.bookingID); got != "needs-action" {
		t.Fatalf("opening the page recorded %q", got)
	}
	for range 2 { // pressing it twice is fine
		if rec := f.accept(tok); rec.Code != http.StatusOK {
			t.Fatalf("accept: %d — %s", rec.Code, rec.Body.String())
		}
	}
	if page := f.managePage(tok); strings.Contains(page, button) || !strings.Contains(page, `class="accepted-note"`) {
		t.Error("manage page still asks after the booker accepted")
	}
	f.step()
	f.wantBookerMail(0)
	f.wantEnded()

	if rec := f.accept("nope"); rec.Code != http.StatusNotFound {
		t.Errorf("unknown token: %d; want 404", rec.Code)
	}

	c := newAcceptanceFixture(t, booking.InviteByCalendar, acceptanceOn)
	ctok := c.token()
	if err := c.h.bookingSvc.CancelByID(context.Background(), c.bookingID, "x"); err != nil {
		t.Fatal(err)
	}
	if rec := c.accept(ctok); rec.Code != http.StatusConflict {
		t.Errorf("accepting a cancelled booking: %d; want 409", rec.Code)
	}

	off := newAcceptanceFixture(t, booking.InviteByCalendar, `{}`)
	if strings.Contains(off.managePage(off.token()), button) {
		t.Error("event type without the checks shows the accept button")
	}
}

// Calnode-sent invites with RSVP tracking: the stored reply is the answer.
func TestAcceptance_calnodeInviteWithTracking(t *testing.T) {
	r := newRSVPFixture(t)
	f := &acceptanceFixture{inviteFixture: r, t: t}
	if rec := f.createEventType(t, "intro", booking.InviteByCalnode); rec.Code != http.StatusCreated {
		t.Fatalf("create event type: %d — %s", rec.Code, rec.Body.String())
	}
	f.patch(acceptanceOn, http.StatusOK)
	f.bookingID, _ = f.book(t, "intro")
	f.step()
	f.step()
	if m := f.wantBookerMail(2)[1]; !strings.Contains(m.Text, cancelNotice) {
		t.Errorf("last nudge:\n%s", m.Text)
	}
	f.step()
	f.wantStatus("cancelled")
}

func (f *acceptanceFixture) addGroupHost() {
	f.t.Helper()
	if _, err := f.h.db.Exec(`INSERT INTO users (id, email, name, iana_timezone, is_admin, created_at)
		VALUES ('host-2', 'two@host.example', 'Two', 'UTC', 0, '2026-01-01T00:00:00Z')`); err != nil {
		f.t.Fatal(err)
	}
	if _, err := f.h.db.Exec(`INSERT INTO booking_hosts (id, booking_id, user_id, is_primary, external_event_id, external_provider)
		VALUES ('bh-2', ?, 'host-2', 0, 'evt-2', 'google')`, f.bookingID); err != nil {
		f.t.Fatal(err)
	}
}

// Each host of a group booking sends an invite. Accepting any one is enough.
func TestAcceptance_groupHosts(t *testing.T) {
	f := newAcceptanceFixture(t, booking.InviteByCalendar, acceptanceOn)
	f.addGroupHost()
	f.guest.byHost = map[string]calendar.GuestInvite{"host-2": {Response: calendar.GuestAccepted}}
	f.step()
	f.wantBookerMail(0)
	f.wantEnded()
}

func TestAcceptance_groupReminderUsesAvailableInviteLink(t *testing.T) {
	f := newAcceptanceFixture(t, booking.InviteByCalendar, acceptanceOn)
	f.addGroupHost()
	f.guest.answer = calendar.GuestTentative
	f.guest.title = "Event without guest link"
	linked := calendar.GuestInvite{
		Response: calendar.GuestNeedsAction,
		Title:    "Strategy call on Google Calendar",
		EventURL: "https://calendar.google.com/calendar/event?eid=group-event",
	}
	f.guest.byHost = map[string]calendar.GuestInvite{"host-2": linked}
	f.step()

	m := f.wantBookerMail(1)[0]
	if !strings.Contains(m.Text, linked.Title) || !strings.Contains(m.Text, linked.EventURL) ||
		!strings.Contains(m.Text, "Jeroen Host, Two") || strings.Contains(m.Text, f.guest.title) {
		t.Errorf("nudge missing the matched calendar title and link:\n%s", m.Text)
	}
	if got := f.rsvpStatus(t, f.bookingID); got != calendar.GuestTentative {
		t.Errorf("RSVP status = %q, want tentative", got)
	}
}

func TestAcceptance_rescheduleAsksAgain(t *testing.T) {
	f := newAcceptanceFixture(t, booking.InviteByCalendar, acceptanceOn)
	f.guest.answer = calendar.GuestAccepted
	f.step()
	f.wantEnded()

	ctx := context.Background()
	b, err := f.h.bookingSvc.Get(ctx, f.bookingID)
	if err != nil {
		t.Fatal(err)
	}
	moved, err := f.h.bookingSvc.Reschedule(ctx, b.ID, b.StartAt.Add(24*time.Hour), b.EndAt.Add(24*time.Hour), "")
	if err != nil {
		t.Fatal(err)
	}
	f.h.rescheduleSideEffects(*moved, b.EventTypeID, b.StartAt, b.EndAt)
	if got := f.rsvpStatus(t, f.bookingID); got != "needs-action" {
		t.Errorf("rsvp_status = %q; the answer was to the old time", got)
	}
	f.wantNext(0, 30*time.Minute)
}

// A new host means a new invite. An answer given to the old one is gone with its event, so
// the final check must not run against an invite nobody was asked about.
func TestAcceptance_reassignStartsOver(t *testing.T) {
	f := newAcceptanceFixture(t, booking.InviteByCalendar, acceptanceOn)
	f.step()
	f.step()
	if _, err := f.h.db.Exec(`INSERT INTO users (id, email, name, iana_timezone, is_admin, created_at)
		VALUES ('host-2', 'two@host.example', 'Two', 'UTC', 0, '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.h.bookingSvc.ReassignHost(context.Background(), f.bookingID, "host-2"); err != nil {
		t.Fatal(err)
	}
	f.step() // would have been the final check
	f.wantStatus("confirmed")
	f.wantNext(0, 30*time.Minute)
}

type failingMailer struct{ mailer.Mailer }

func (failingMailer) Send(context.Context, mailer.Message) error { return errors.New("smtp down") }

// The webhook is what sends texts, so a retried email must not raise it twice.
func TestAcceptance_webhook(t *testing.T) {
	f := &acceptanceFixture{inviteFixture: newInviteFixture(t, true), t: t}
	svc, err := webhook.New(f.h.db, "")
	if err != nil {
		t.Fatal(err)
	}
	f.h.SetWebhookSvc(svc)
	f.guest = &answeringProvider{inviteProvider: f.cal, answer: calendar.GuestNeedsAction}
	cal := calendar.NewService(f.h.db)
	cal.Register(f.guest)
	f.h.SetCalendar(cal)
	f.createEventType(t, "intro", booking.InviteByCalendar)
	f.patch(acceptanceOn, http.StatusOK)
	f.bookingID, _ = f.book(t, "intro")
	b, err := f.h.bookingSvc.Get(context.Background(), f.bookingID)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.CreateWithOptions(context.Background(), b.HostID, "https://sms.example/hook",
		[]string{"booking.acceptance_nudge"}, webhook.Options{Fields: []string{"attendee_email", "rsvp_status"}}); err != nil {
		t.Fatal(err)
	}

	working := f.h.mailer
	f.h.mailer = failingMailer{}
	f.step()
	f.wantNext(0, 5*time.Minute)
	f.h.mailer = working
	f.step()
	f.wantBookerMail(1)

	var n int
	var payload string
	if err := f.h.db.QueryRow(`SELECT COUNT(*), MAX(payload) FROM webhook_deliveries WHERE event = 'booking.acceptance_nudge'`).Scan(&n, &payload); err != nil {
		t.Fatal(err)
	}
	var got struct{ Data map[string]any }
	if err := json.Unmarshal([]byte(payload), &got); err != nil {
		t.Fatal(err)
	}
	if n != 1 || fmt.Sprint(got.Data) != fmt.Sprint(map[string]any{
		"attendee_email": inviteBookerEmail, "rsvp_status": "needs-action", "nudge_number": 1}) {
		t.Errorf("%d deliveries, data %v", n, got.Data)
	}

	// Moved away and back to the same time: that is a new invite, so a new nudge.
	for _, by := range []time.Duration{24 * time.Hour, -24 * time.Hour} {
		b, err := f.h.bookingSvc.Get(context.Background(), f.bookingID)
		if err != nil {
			t.Fatal(err)
		}
		moved, err := f.h.bookingSvc.Reschedule(context.Background(), b.ID, b.StartAt.Add(by), b.EndAt.Add(by), "")
		if err != nil {
			t.Fatal(err)
		}
		f.h.rescheduleSideEffects(*moved, b.EventTypeID, b.StartAt, b.EndAt)
	}
	f.step()
	if err := f.h.db.QueryRow(`SELECT COUNT(*) FROM webhook_deliveries WHERE event = 'booking.acceptance_nudge'`).Scan(&n); err != nil || n != 2 {
		t.Errorf("%d deliveries after moving there and back (%v); want 2", n, err)
	}
}

func TestAcceptance_testEmailPreviewsTheEventAndActions(t *testing.T) {
	f := newAcceptanceFixture(t, booking.InviteByCalendar, `{"msg_acceptance":"Please RSVP","subj_acceptance":"Confirming your call"}`)
	avatarPath := f.uploadHostAvatar()
	last := f.sendAcceptancePreview()
	if last.Subject != "[TEST] Confirming your call" || len(last.To) != 1 || last.To[0] != inviteHostEmail {
		t.Fatalf("unexpected preview envelope: %q to %v", last.Subject, last.To)
	}
	for _, want := range []string{"This is a preview.", "Intro with Alex Johnson", "Jeroen Host", "Please RSVP", "Yes, I", "Open calendar event"} {
		if !strings.Contains(last.Text, want) || !strings.Contains(last.HTML, want) {
			t.Errorf("test email missing %q", want)
		}
	}
	if !strings.Contains(last.HTML, `src="https://book.team.example`+avatarPath+`"`) {
		t.Error("test email missing the host photo")
	}
	if strings.Contains(last.HTML, "href=") || strings.Contains(last.Text, "/manage/") {
		t.Error("test email links to a real or nonexistent booking")
	}
}

func TestAcceptance_richNotePersistsAndSendsInBothPaths(t *testing.T) {
	const png = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+ip1sAAAAASUVORK5CYII="
	const source = `<p><b>See you soon</b><img src="data:image/png;base64,` + png + `" alt="Office entrance" onload="discarded"></p>`
	data, err := json.Marshal(map[string]string{"msg_acceptance_html": source, "subj_acceptance": "Please RSVP"})
	if err != nil {
		t.Fatal(err)
	}
	f := newAcceptanceFixture(t, booking.InviteByCalendar, acceptanceOn)
	f.patch(string(data), http.StatusOK)

	get := f.do(t, f.h.GetEventType, http.MethodGet, "/v1/event-types/intro", "")
	var saved eventTypeJSON
	if err := json.Unmarshal(get.Body.Bytes(), &saved); err != nil || get.Code != http.StatusOK {
		t.Fatalf("read event type: %d %v", get.Code, err)
	}
	const sanitized = `<p><b>See you soon</b><img src="data:image/png;base64,` + png + `" alt="Office entrance"></p>`
	if saved.MsgAcceptanceHTML == nil || *saved.MsgAcceptanceHTML != sanitized {
		t.Fatalf("rich note did not round-trip through settings: %s", get.Body.String())
	}
	list := f.do(t, f.h.ListEventTypes, http.MethodGet, "/v1/event-types", "")
	if list.Code != http.StatusOK || strings.Contains(list.Body.String(), png) {
		t.Fatalf("event type list included the image data or failed: %d", list.Code)
	}

	preview := f.sendAcceptancePreview()
	f.step()
	nudge := f.wantBookerMail(1)[0]
	for _, msg := range []mailer.Message{*preview, nudge} {
		if len(msg.Attachments) != 1 {
			t.Fatalf("%s has %d attachments, want 1", msg.Subject, len(msg.Attachments))
		}
		img := msg.Attachments[0]
		if img.ContentID == "" || img.ContentType != "image/png" || base64.StdEncoding.EncodeToString(img.Content) != png {
			t.Errorf("%s has the wrong inline image", msg.Subject)
		}
		if !strings.Contains(msg.Text, "See you soon\nOffice entrance") ||
			!strings.Contains(msg.HTML, "<b>See you soon</b>") ||
			!strings.Contains(msg.HTML, `src="cid:`+img.ContentID+`"`) {
			t.Errorf("%s is missing formatting, the image, or the plain-text fallback", msg.Subject)
		}
	}
	if nudge.Subject != "Please RSVP" || preview.Subject != "[TEST] Please RSVP" || !strings.Contains(nudge.HTML, "/manage/") {
		t.Error("rich notes changed the subject or removed the real email's confirmation link")
	}
	updated := f.patch(`{"msg_acceptance":"Legacy API edit"}`, http.StatusOK)
	if strings.Contains(updated, `"msg_acceptance_html"`) || !strings.Contains(f.sendAcceptancePreview().HTML, "Legacy API edit") {
		t.Error("plain-only PATCH did not replace the rich note")
	}
	longNote := strings.Repeat("a", 2001)
	longData, err := json.Marshal(map[string]string{"msg_acceptance": longNote, "msg_acceptance_html": "<p>" + longNote + "</p>"})
	if err != nil {
		t.Fatal(err)
	}
	f.patch(string(longData), http.StatusOK)
	if msg := f.sendAcceptancePreview(); !strings.Contains(msg.HTML, longNote) || !strings.Contains(msg.Text, longNote) {
		t.Error("preview did not include the full rich note")
	}
	f.patch(fmt.Sprintf(`{"msg_acceptance":%q}`, longNote), http.StatusBadRequest)
}

func TestAcceptance_testEmailFollowsInviteDelivery(t *testing.T) {
	for _, tc := range []struct {
		name, delivery, provider string
		trackMail, askCalendar   bool
	}{
		{name: "Outlook", delivery: booking.InviteByCalendar, provider: "microsoft", askCalendar: true},
		{name: "No calendar", delivery: booking.InviteByCalendar},
		{name: "Calnode RSVP", delivery: booking.InviteByCalnode, trackMail: true, askCalendar: true},
		{name: "Integration", delivery: booking.InviteByNone, provider: "google"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAcceptanceFixture(t, tc.delivery, `{}`)
			if _, err := f.h.db.Exec(`UPDATE calendar_connections SET provider = COALESCE(NULLIF(?, ''), provider), is_destination = ?`, tc.provider, tc.provider != ""); err != nil {
				t.Fatal(err)
			}
			if tc.provider == "microsoft" {
				f.h.getCal().Register(&answeringProvider{inviteProvider: f.cal, provider: tc.provider})
			}
			if tc.trackMail {
				if _, err := f.h.db.Exec(`UPDATE server_settings SET rsvp_address = ?, resend_webhook_secret_enc = 'configured', resend_api_key_enc = 'configured' WHERE id = 1`, rsvpInbox); err != nil {
					t.Fatal(err)
				}
			}
			m := f.sendAcceptancePreview()
			if strings.Contains(m.Text, "accept the calendar invite") != tc.askCalendar ||
				strings.Contains(m.HTML, "Open calendar event") {
				t.Errorf("preview has the wrong actions for %s:\n%s", tc.name, m.Text)
			}
		})
	}
}

func TestAcceptance_testEmailUsesConfiguredHostAndLocale(t *testing.T) {
	f := newAcceptanceFixture(t, booking.InviteByCalendar, `{}`)
	f.addGroupHost()
	if _, err := f.h.db.Exec(`UPDATE event_types SET routing_mode = 'round_robin' WHERE slug = 'intro'`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.h.db.Exec(`INSERT INTO event_type_hosts (id, event_type_id, user_id, role, priority)
		SELECT 'preview-host', id, 'host-2', 'rotation', 0 FROM event_types WHERE slug = 'intro'`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.h.db.Exec(`UPDATE server_settings SET fallback_locale = 'es' WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	m := f.sendAcceptancePreview()
	if !strings.Contains(m.Text, "vista previa") || !strings.Contains(m.Text, "Two") ||
		strings.Contains(m.Text, "Jeroen Host") || !strings.Contains(m.HTML, `lang="es"`) {
		t.Errorf("preview missing the assigned host or the configured language:\n%s", m.Text)
	}
}

func (f *acceptanceFixture) sendAcceptancePreview() *mailer.Message {
	f.t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/v1/event-types/intro/test-email", strings.NewReader(`{"type":"acceptance"}`))
	req.Header.Set("X-API-Key", f.apiKey)
	req.SetPathValue("slug", "intro")
	rec := httptest.NewRecorder()
	f.h.RequireAuth(f.h.SendTestEmail)(rec, req)
	if rec.Code != http.StatusOK {
		f.t.Fatalf("test email: %d — %s", rec.Code, rec.Body.String())
	}
	f.mail.mu.Lock()
	defer f.mail.mu.Unlock()
	for i := len(f.mail.msgs) - 1; i >= 0; i-- {
		if msg := f.mail.msgs[i]; strings.HasPrefix(msg.Subject, "[TEST]") {
			return &msg
		}
	}
	f.t.Fatal("test email missing from capture")
	return nil
}

func (f *acceptanceFixture) uploadHostAvatar() string {
	f.t.Helper()
	f.h.SetDataDir(f.t.TempDir())
	var body bytes.Buffer
	upload := multipart.NewWriter(&body)
	part, err := upload.CreateFormFile("avatar", "profile.png")
	if err != nil {
		f.t.Fatal(err)
	}
	if _, err := part.Write(pngOfSize(f.t, 28, 28)); err != nil {
		f.t.Fatal(err)
	}
	if err := upload.Close(); err != nil {
		f.t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/users/me/avatar", &body)
	req.Header.Set("X-API-Key", f.apiKey)
	req.Header.Set("Content-Type", upload.FormDataContentType())
	rec := httptest.NewRecorder()
	f.h.RequireAuth(f.h.UploadAvatar)(rec, req)
	var reply struct {
		URL string `json:"avatar_url"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &reply) != nil || reply.URL == "" {
		f.t.Fatalf("avatar upload: %d — %s", rec.Code, rec.Body.String())
	}
	return reply.URL
}

// With no email there was no warning, so there is no cancellation.
func TestAcceptance_noEmailNoCancel(t *testing.T) {
	f := newAcceptanceFixture(t, booking.InviteByCalendar, acceptanceOn)
	f.h.mailer = &mailer.Noop{}
	f.step()
	f.step()
	f.wantEnded()
	f.wantStatus("confirmed")
}

func TestAcceptance_settings(t *testing.T) {
	f := newAcceptanceFixture(t, booking.InviteByCalendar, acceptanceOn)
	body := f.patch(`{"acceptance_nudge_minutes":[45,120,240],"acceptance_cancel_after_minutes":60,"msg_acceptance":"Ping me when done","subj_acceptance":"Coming?"}`, http.StatusOK)
	for _, want := range []string{`"acceptance_nudge_minutes":[45,120,240]`, `"acceptance_cancel_after_minutes":60`, `"msg_acceptance":"Ping me when done"`} {
		if !strings.Contains(body, want) {
			t.Errorf("response lacks %s: %s", want, body)
		}
	}
	f.step()
	if m := f.wantBookerMail(1)[0]; m.Subject != "Coming?" || !strings.Contains(m.Text, "Ping me when done") {
		t.Errorf("custom text missing: %q\n%s", m.Subject, m.Text)
	}
	for _, bad := range []string{
		`{"acceptance_nudge_minutes":[]}`, `{"acceptance_nudge_minutes":[1]}`, `{"acceptance_nudge_minutes":[30,99999]}`,
		`{"acceptance_nudge_minutes":[30,30,30,30,30,30]}`, `{"acceptance_cancel_after_minutes":-1}`, `{"acceptance_cancel_after_minutes":2}`,
	} {
		f.patch(bad, http.StatusBadRequest)
	}
	// The editor submits every field on every save, so a stored value the rules reject must
	// not block an unrelated edit.
	if _, err := f.h.db.Exec(`UPDATE event_types SET acceptance_nudge_minutes = '[1]', acceptance_cancel_after_minutes = 2`); err != nil {
		t.Fatal(err)
	}
	f.patch(`{"name":"Renamed","acceptance_nudge_minutes":[1],"acceptance_cancel_after_minutes":2}`, http.StatusOK)
}

func TestNextDaytime(t *testing.T) {
	for _, tc := range []struct{ name, tz, in, want string }{
		{"daytime stays", "Europe/Warsaw", "2026-07-01T10:00:00Z", "2026-07-01T10:00:00Z"},
		{"late evening waits for morning", "Europe/Warsaw", "2026-07-01T20:30:00Z", "2026-07-02T06:00:00Z"},
		{"small hours wait for the same morning", "Europe/Warsaw", "2026-07-02T02:00:00Z", "2026-07-02T06:00:00Z"},
		{"21:00 is already night", "UTC", "2026-07-01T21:00:00Z", "2026-07-02T08:00:00Z"},
		{"08:00 is daytime", "UTC", "2026-07-01T08:00:00Z", "2026-07-01T08:00:00Z"},
		{"month end", "UTC", "2026-07-31T23:00:00Z", "2026-08-01T08:00:00Z"},
		{"clocks go forward overnight", "Europe/Warsaw", "2026-03-28T22:00:00Z", "2026-03-29T06:00:00Z"},
		{"unknown timezone", "Mars/Base", "2026-07-01T23:00:00Z", "2026-07-01T23:00:00Z"},
		{"no timezone", "", "2026-07-01T23:00:00Z", "2026-07-01T23:00:00Z"},
	} {
		in, _ := time.Parse(time.RFC3339, tc.in)
		if got := nextDaytime(in, tc.tz).UTC().Format(time.RFC3339); got != tc.want {
			t.Errorf("%s: %s; want %s", tc.name, got, tc.want)
		}
	}
}
