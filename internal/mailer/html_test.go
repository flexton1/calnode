package mailer

import (
	"strings"
	"testing"
	"time"

	"github.com/calnode/calnode/internal/i18n"
)

func sampleBookingData() BookingData {
	start := time.Date(2026, 6, 22, 21, 0, 0, 0, time.UTC) // 9am NZST
	return BookingData{
		BookingID:         "abc-123",
		EventTypeName:     "20-minute call",
		EventTypeSlug:     "intro",
		HostName:          "Wynne Pirini",
		HostEmail:         "host@example.com",
		OrganizerName:     "Alex Johnson",
		OrganizerEmail:    "alex@example.com",
		OrganizerTimezone: "Pacific/Auckland",
		StartAt:           start,
		EndAt:             start.Add(20 * time.Minute),
		PreviousStartAt:   start.AddDate(0, 0, -1),
		PreviousEndAt:     start.AddDate(0, 0, -1).Add(20 * time.Minute),
		ManageURL:         "https://booking.example.com/manage/tok",
		BaseURL:           "https://booking.example.com",
		BrandName:         "Orchestratr",
	}
}

// Every HTML template must render to non-empty output (renderHTML returns "" on
// any execution error, so empty means a broken template).
func TestRenderHTML_allTemplates(t *testing.T) {
	d := sampleBookingData()
	cases := map[string]string{
		"confirm-org":     renderHTML(htmlConfirmOrg, d),
		"confirm-host":    renderHTML(htmlConfirmHost, d),
		"cancel-org":      renderHTML(htmlCancelOrg, d),
		"cancel-host":     renderHTML(htmlCancelHost, d),
		"reschedule-org":  renderHTML(htmlRescheduleOrg, d),
		"reschedule-host": renderHTML(htmlRescheduleHost, d),
		"reminder-org":    renderHTML(htmlReminderOrg, d),
		"acceptance-org":  renderHTML(htmlAcceptanceOrg, d),
	}
	for name, out := range cases {
		if strings.TrimSpace(out) == "" {
			t.Errorf("%s: rendered empty HTML (template error)", name)
			continue
		}
		if !strings.Contains(out, "20-minute call") {
			t.Errorf("%s: missing event name", name)
		}
		// No logo set → no logo header bar, and no repeated brand wordmark in body.
		if strings.Contains(out, "<img") {
			t.Errorf("%s: rendered a logo <img> with no LogoURL set", name)
		}
	}

	// Attendee confirmation must carry the calendar buttons and manage link.
	conf := cases["confirm-org"]
	if !strings.Contains(conf, "calendar.google.com") || !strings.Contains(conf, "outlook.office.com") {
		t.Error("confirm-org: missing add-to-calendar links")
	}
	if !strings.Contains(conf, "/manage/tok") {
		t.Error("confirm-org: missing manage link")
	}

	// With a logo, the header renders the image with the brand as alt text.
	d.LogoURL = "https://cdn.example.com/logo.png"
	withLogo := renderHTML(htmlConfirmOrg, d)
	if !strings.Contains(withLogo, `src="https://cdn.example.com/logo.png"`) {
		t.Error("confirm-org: logo image not rendered when LogoURL set")
	}
	if !strings.Contains(withLogo, `alt="Orchestratr"`) {
		t.Error("confirm-org: logo alt should be the brand name")
	}

	// With a banner, it renders full-width below the logo, with no border/padding.
	d.BannerURL = "https://cdn.example.com/banner.png"
	d.BannerOpacity = 60
	withBanner := renderHTML(htmlConfirmOrg, d)
	if !strings.Contains(withBanner, `src="https://cdn.example.com/banner.png"`) {
		t.Error("confirm-org: banner image not rendered when BannerURL set")
	}
	if !strings.Contains(withBanner, `opacity:0.6`) {
		t.Error("confirm-org: banner opacity not applied")
	}
	if strings.Index(withBanner, "cdn.example.com/logo.png") > strings.Index(withBanner, "cdn.example.com/banner.png") {
		t.Error("confirm-org: banner should render after the logo, not before")
	}
}

func TestRenderAcceptance_UsesExistingCalendarEvent(t *testing.T) {
	d := sampleBookingData()
	d.Locale = i18n.Get("es")
	d.CalendarEventTitle = "Planning <Q2>"
	d.CalendarEventURL = "https://calendar.google.com/calendar/event?eid=booked&hl=es"
	d.AcceptanceHosts = []BookingHost{
		{Name: "Ana & Co", AvatarURL: "https://booking.example.com/avatars/ana"},
		{Name: "Luis"},
	}
	_, body, html, ok := RenderBody("acceptance", d)
	if !ok {
		t.Fatal("acceptance email template missing")
	}
	for _, want := range []string{"Planning <Q2>", "Ana & Co, Luis", "Abrir evento del calendario", d.CalendarEventURL, d.ManageURL} {
		if !strings.Contains(body, want) {
			t.Errorf("plain-text email missing %q", want)
		}
	}
	for _, want := range []string{
		"Planning &lt;Q2&gt;", "Ana &amp; Co", "Luis", "Abrir evento del calendario",
		`href="https://calendar.google.com/calendar/event?eid=booked&amp;hl=es"`,
		`src="https://booking.example.com/avatars/ana"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("HTML email missing %q", want)
		}
	}
	if strings.Count(html, "<img") != 1 || strings.Contains(html, "action=TEMPLATE") || strings.Contains(body, "action=TEMPLATE") {
		t.Error("acceptance email added an unexpected image or a new-event link")
	}
}

func TestRenderAcceptance_ShowsBothDatesForAnOvernightEvent(t *testing.T) {
	d := sampleBookingData()
	d.StartAt = time.Date(2026, 6, 22, 23, 30, 0, 0, time.UTC)
	d.EndAt = d.StartAt.Add(time.Hour)
	d.OrganizerTimezone = "UTC"
	_, text, html, _ := RenderBody("acceptance", d)
	for _, want := range []string{d.StartFmt(), d.EndFmt()} {
		if !strings.Contains(text, want) || !strings.Contains(html, want) {
			t.Errorf("acceptance reminder is missing %q from the text or HTML", want)
		}
	}
}

func TestBookingData_Brand(t *testing.T) {
	if got := (BookingData{}).Brand(); got != "Calnode" {
		t.Errorf("Brand() empty = %q; want Calnode", got)
	}
	if got := (BookingData{BrandName: "Acme"}).Brand(); got != "Acme" {
		t.Errorf("Brand() set = %q; want Acme", got)
	}
}
