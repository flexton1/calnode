package mailer

import (
	"encoding/base64"
	"strings"
	"testing"
)

const acceptancePNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+ip1sAAAAASUVORK5CYII="

func TestAcceptanceNoteSanitizesEditorHTML(t *testing.T) {
	input := `<div class="pre"><strong>Before &amp; after</strong><script>discard-script</script>` +
		`<a href="jav&#x61;script:discard-link">Plain label</a><span style="display:none">Text</span>` +
		`<a href="https://example.org/?a=1&amp;b=2" onclick="discard-handler">Details</a>` +
		`<img src="https://example.org/remote.png"><svg><desc>discard-svg</desc></svg>` +
		`<img src="data:image/png;base64,` + acceptancePNG + `" alt="A &amp; B" onload="discard-load"></div>`
	want := `<div><strong>Before &amp; after</strong>Plain labelText` +
		`<a href="https://example.org/?a=1&amp;b=2">Details</a><img src="data:image/png;base64,` + acceptancePNG + `" alt="A &amp; B"></div>`
	got, err := SanitizeAcceptanceHTML(input)
	if err != nil || got != want {
		t.Fatalf("sanitized HTML = %q, %v; want %q", got, err, want)
	}
	if roundTrip, err := SanitizeAcceptanceHTML(got); err != nil || roundTrip != got {
		t.Fatalf("saving the sanitized HTML changed it: %q, %v", roundTrip, err)
	}
}

func TestAcceptanceNoteRejectsInvalidImagesAndOversizedMarkup(t *testing.T) {
	img := `<img src="data:image/png;base64,` + acceptancePNG + `">`
	for _, tc := range []struct{ input, errorText string }{
		{`<img src="data:image/png;base64,XYZ!">`, "invalid acceptance image data"},
		{`<img src="data:image/jpeg;base64,` + acceptancePNG + `">`, "invalid acceptance image data"},
		{`<img src="data:image/svg+xml;base64,` + acceptancePNG + `">`, "must be JPEG, PNG, GIF, or WebP"},
		{strings.Repeat(img, maxAcceptanceImages+1), "up to 8 images"},
		{strings.Repeat("x", MaxAcceptanceMarkupBytes+1), "formatting and text exceed 32 KB"},
	} {
		if _, err := SanitizeAcceptanceHTML(tc.input); err == nil || !strings.Contains(err.Error(), tc.errorText) {
			t.Errorf("SanitizeAcceptanceHTML returned %v, want %q", err, tc.errorText)
		}
	}
}

func TestRenderBookingMessageIncludesInlineAcceptanceImage(t *testing.T) {
	d := sampleBookingData()
	d.CustomNote = "Legacy note"
	d.AcceptanceMessageHTML = `<p>Review <strong>the plan</strong>.</p>` +
		`<ul><li><a href="https://example.org/plan">Instructions</a></li></ul>` +
		`<p><img src="data:image/png;base64,` + acceptancePNG + `" alt="Office photo"></p>`
	msg, ok := RenderBookingMessage("acceptance", d)
	if !ok || len(msg.Attachments) != 1 {
		t.Fatalf("acceptance message built=%v with %d attachments", ok, len(msg.Attachments))
	}
	img := msg.Attachments[0]
	if img.ContentID == "" || img.ContentType != "image/png" || base64.StdEncoding.EncodeToString(img.Content) != acceptancePNG {
		t.Fatalf("wrong image attachment: %+v", img)
	}
	for _, want := range []string{`<strong>the plan</strong>`, `src="cid:` + img.ContentID + `"`, `alt="Office photo"`, d.ManageURL} {
		if !strings.Contains(msg.HTML, want) {
			t.Errorf("acceptance HTML missing %q", want)
		}
	}
	for _, want := range []string{"Review the plan.", "- Instructions (https://example.org/plan)", "Office photo", d.ManageURL} {
		if !strings.Contains(msg.Text, want) {
			t.Errorf("acceptance text missing %q", want)
		}
	}
	if strings.Contains(msg.HTML, "data:image") || strings.Contains(msg.HTML+msg.Text, d.CustomNote) {
		t.Error("acceptance message included the data URL or duplicated the custom note")
	}
}
