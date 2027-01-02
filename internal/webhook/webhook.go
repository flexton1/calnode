package webhook

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/calnode/calnode/internal/uid"
)

var ErrNotFound = errors.New("webhook: not found")

type Webhook struct {
	ID           string
	UserID       string
	URL          string
	Events       []string
	Fields       []string // payload field keys; nil means the default set for CalNode
	Format       string
	EventTypeIDs []string // empty means all eligible event types
	IsActive     bool
	CreatedAt    time.Time
}

// Payload field keys (the JSON keys in a delivery's "data" object).
const (
	FieldID              = "id"
	FieldStatus          = "status"
	FieldStartAt         = "start_at"
	FieldEndAt           = "end_at"
	FieldCreatedAt       = "created_at"
	FieldLocation        = "location_value"
	FieldCancelReason    = "cancellation_reason"
	FieldPreviousStartAt = "previous_start_at"
	FieldPreviousEndAt   = "previous_end_at"
	FieldEventTypeSlug   = "event_type_slug"
	FieldEventTypeName   = "event_type_name"
	FieldHostID          = "host_id"
	FieldHostName        = "host_name"
	FieldHostEmail       = "host_email"
	FieldAttendeeName    = "attendee_name"
	FieldAttendeeEmail   = "attendee_email"
	FieldAttendeeTZ      = "attendee_timezone"
	FieldAnswers         = "answers"
	FieldPaymentStatus   = "payment_status"
	FieldAmountPaid      = "amount_paid_cents"
	FieldCurrency        = "amount_paid_currency"
	FieldRSVPStatus      = "rsvp_status"
	FieldInviteDelivery  = "invite_delivery"
)

// Reminder offsets describe which reminder fired and are independent of field selection.
const (
	FieldHoursBefore   = "hours_before"
	FieldMinutesBefore = "minutes_before"
)

// FieldNudgeNumber is the same for booking.acceptance_nudge: which nudge this is, from 1.
const FieldNudgeNumber = "nudge_number"

// FieldAnswersPending is sent only while it is true, on any event of such a booking that
// carries it: the attendee still has to answer the required intake questions.
const FieldAnswersPending = "answers_pending"

// AllFields is every selectable field, in payload order. Used to validate config
// and (UI) to render the checkbox list.
var AllFields = []string{
	FieldID, FieldStatus, FieldStartAt, FieldEndAt, FieldCreatedAt,
	FieldLocation, FieldCancelReason, FieldPreviousStartAt, FieldPreviousEndAt,
	FieldEventTypeSlug, FieldEventTypeName,
	FieldHostID, FieldHostName, FieldHostEmail,
	FieldAttendeeName, FieldAttendeeEmail, FieldAttendeeTZ, FieldAnswers,
	FieldPaymentStatus, FieldAmountPaid, FieldCurrency, FieldRSVPStatus,
	FieldInviteDelivery,
}

// defaultFields reproduces the original payload (no PII, no answers) so a webhook with no
// field config (fields IS NULL) keeps its historical shape. Payment fields are included but
// omitempty, so free bookings are byte-identical to before; only paid bookings gain them.
// FieldInviteDelivery is opt-in for the same reason: every booking has a value, so adding
// it here would change the payload of every unconfigured webhook.
var defaultFields = []string{
	FieldID, FieldEventTypeSlug, FieldHostID, FieldStartAt, FieldEndAt,
	FieldStatus, FieldLocation, FieldCancelReason, FieldCreatedAt,
	FieldPreviousStartAt, FieldPreviousEndAt,
	FieldPaymentStatus, FieldAmountPaid, FieldCurrency, FieldRSVPStatus,
}

var validField = func() map[string]bool {
	m := make(map[string]bool, len(AllFields))
	for _, f := range AllFields {
		m[f] = true
	}
	return m
}()

// ValidFields filters fields to known keys, preserving order. Used to sanitise
// caller-supplied config.
func ValidFields(fields []string) []string {
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		if validField[f] {
			out = append(out, f)
		}
	}
	return out
}

type Delivery struct {
	ID              string
	WebhookID       string
	BookingID       string
	Event           string
	Status          string
	ResponseStatus  *int
	AttemptCount    int
	LastAttemptedAt *string
}

// BookingPayload carries booking data from the event producer to the webhook service.
type BookingPayload struct {
	ID                 string `json:"id"`
	EventTypeSlug      string `json:"event_type_slug"`
	HostID             string `json:"host_id"`
	StartAt            string `json:"start_at"`
	EndAt              string `json:"end_at"`
	Status             string `json:"status"`
	CancellationReason string `json:"cancellation_reason,omitempty"`
	LocationValue      string `json:"location_value,omitempty"`
	CreatedAt          string `json:"created_at"`
	PreviousStartAt    string `json:"previous_start_at,omitempty"`
	PreviousEndAt      string `json:"previous_end_at,omitempty"`
	PaymentStatus      string `json:"payment_status,omitempty"`
	AmountPaidCents    int    `json:"amount_paid_cents,omitempty"`
	AmountPaidCurrency string `json:"amount_paid_currency,omitempty"`
	// RSVPStatus is the booker's answer to the invite. booking.rsvp carries accepted,
	// declined or tentative; booking.acceptance_nudge carries needs-action or tentative, or
	// nothing when the answer could not be read.
	RSVPStatus string `json:"rsvp_status,omitempty"`
	// HoursBefore is included for whole-hour reminders for existing webhook consumers.
	HoursBefore int `json:"hours_before,omitempty"`
	// MinutesBefore identifies the reminder offset, including subhour reminders.
	MinutesBefore int `json:"minutes_before,omitempty"`
	// NudgeNumber is which acceptance nudge this is, from 1; set on booking.acceptance_nudge
	// only, and always sent with it, like HoursBefore.
	NudgeNumber int `json:"nudge_number,omitempty"`
	// Used only by the Calendly-format booking.created webhook.
	BaseURL string `json:"-"`
	// AnswersPending: required intake answers will follow. Native payloads say so. The
	// Calendly format cannot, and its receivers judge a booking by its answers, so those
	// webhooks get booking.created only once the answers are in (LateAnswers).
	AnswersPending bool `json:"-"`
	LateAnswers    bool `json:"-"`
}

type Service struct {
	db  *sql.DB
	key [32]byte
}

// New creates a Service. If encKeyHex is empty an ephemeral key is generated
// (secrets won't survive restarts but the server still works in dev/test).
func New(db *sql.DB, encKeyHex string) (*Service, error) {
	s := &Service{db: db}
	if encKeyHex != "" {
		b, err := hex.DecodeString(encKeyHex)
		if err != nil || len(b) != 32 {
			return nil, fmt.Errorf("webhook: encryption key must be 64 hex chars")
		}
		copy(s.key[:], b)
	} else {
		if _, err := io.ReadFull(rand.Reader, s.key[:]); err != nil {
			return nil, fmt.Errorf("webhook: generate ephemeral key: %w", err)
		}
	}
	return s, nil
}

// Create registers a webhook with the original CalNode payload and default fields.
func (s *Service) Create(ctx context.Context, userID, url string, events []string) (*Webhook, string, error) {
	return s.CreateWithOptions(ctx, userID, url, events, Options{})
}

type Options struct {
	Format       string
	Fields       []string
	EventTypeIDs []string
}

// CreateWithOptions saves a subscription and returns its signing secret once.
func (s *Service) CreateWithOptions(ctx context.Context, userID, url string, events []string, opts Options) (*Webhook, string, error) {
	if opts.Format == "" {
		opts.Format = FormatCalnode
	}
	if opts.EventTypeIDs == nil {
		opts.EventTypeIDs = []string{}
	}
	var fieldsJSON any
	if opts.Fields != nil {
		opts.Fields = ValidFields(opts.Fields)
		fb, _ := json.Marshal(opts.Fields)
		fieldsJSON = string(fb)
	}
	eventTypeIDsJSON, _ := json.Marshal(opts.EventTypeIDs)

	rawSecret := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, rawSecret); err != nil {
		return nil, "", fmt.Errorf("webhook: generate secret: %w", err)
	}
	plainSecret := hex.EncodeToString(rawSecret)

	encSecret, err := s.encrypt(rawSecret)
	if err != nil {
		return nil, "", fmt.Errorf("webhook: encrypt secret: %w", err)
	}

	eventsJSON, err := json.Marshal(events)
	if err != nil {
		return nil, "", fmt.Errorf("webhook: marshal events: %w", err)
	}

	id := uid.New()
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO webhooks (id, user_id, url, events, secret_enc, fields, format, event_type_ids)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		id, userID, url, string(eventsJSON), encSecret, fieldsJSON, opts.Format, string(eventTypeIDsJSON))
	if err != nil {
		return nil, "", fmt.Errorf("webhook: insert: %w", err)
	}

	wh := &Webhook{
		ID:           id,
		UserID:       userID,
		URL:          url,
		Events:       events,
		Fields:       opts.Fields,
		Format:       opts.Format,
		EventTypeIDs: opts.EventTypeIDs,
		IsActive:     true,
		CreatedAt:    time.Now().UTC(),
	}
	return wh, plainSecret, nil
}

type Changes struct {
	Events       *[]string
	Fields       *[]string
	EventTypeIDs *[]string
}

// Update applies the provided changes to a user's subscription. It returns
// ErrNotFound when the subscription does not belong to userID.
func (s *Service) Update(ctx context.Context, userID, id string, changes Changes) error {
	var set []string
	var args []any
	if changes.Events != nil {
		eb, _ := json.Marshal(*changes.Events)
		set = append(set, "events = ?")
		args = append(args, string(eb))
	}
	if changes.Fields != nil {
		fb, _ := json.Marshal(ValidFields(*changes.Fields))
		set = append(set, "fields = ?")
		args = append(args, string(fb))
	}
	if changes.EventTypeIDs != nil {
		typeIDs := *changes.EventTypeIDs
		if typeIDs == nil {
			typeIDs = []string{}
		}
		tb, _ := json.Marshal(typeIDs)
		set = append(set, "event_type_ids = ?")
		args = append(args, string(tb))
	}
	if len(set) == 0 {
		return nil
	}
	args = append(args, id, userID)
	res, err := s.db.ExecContext(ctx,
		`UPDATE webhooks SET `+strings.Join(set, ", ")+` WHERE id = ? AND user_id = ?`, args...) // #nosec G202 -- set is built above from hardcoded "col = ?" literals only; every value is bound via args...
	if err != nil {
		return fmt.Errorf("webhook: update: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// FormatForUser returns the format of an existing subscription owned by userID.
func (s *Service) FormatForUser(ctx context.Context, userID, id string) (string, error) {
	var format string
	err := s.db.QueryRowContext(ctx, `SELECT format FROM webhooks WHERE id = ? AND user_id = ?`, id, userID).Scan(&format)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return format, err
}

// List returns all webhooks for a user, most recent first.
func (s *Service) List(ctx context.Context, userID string) ([]Webhook, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, url, events, fields, is_active, created_at, format, event_type_ids
		FROM webhooks WHERE user_id = ? ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, fmt.Errorf("webhook: list: %w", err)
	}
	defer rows.Close()

	var out []Webhook
	for rows.Next() {
		var wh Webhook
		var eventsJSON, eventTypeIDsJSON string
		var fieldsJSON sql.NullString
		var isActive int
		var createdAt string
		if err := rows.Scan(&wh.ID, &wh.URL, &eventsJSON, &fieldsJSON, &isActive, &createdAt, &wh.Format, &eventTypeIDsJSON); err != nil {
			return nil, fmt.Errorf("webhook: scan: %w", err)
		}
		wh.UserID = userID
		wh.IsActive = isActive == 1
		_ = json.Unmarshal([]byte(eventsJSON), &wh.Events)
		if err := json.Unmarshal([]byte(eventTypeIDsJSON), &wh.EventTypeIDs); err != nil {
			return nil, fmt.Errorf("webhook: decode event type filters: %w", err)
		}
		if wh.Format == FormatCalnode {
			if fieldsJSON.Valid && fieldsJSON.String != "" {
				_ = json.Unmarshal([]byte(fieldsJSON.String), &wh.Fields)
			}
			if len(wh.Fields) == 0 {
				wh.Fields = defaultFields
			}
		}
		if t, err := time.Parse(time.RFC3339Nano, createdAt); err == nil {
			wh.CreatedAt = t
		}
		out = append(out, wh)
	}
	return out, rows.Err()
}

// Delete removes a webhook owned by userID. Returns ErrNotFound if it doesn't exist.
func (s *Service) Delete(ctx context.Context, userID, id string) error {
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM webhooks WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return fmt.Errorf("webhook: delete: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// enrichedBooking is the full set of values available to a webhook payload,
// gathered once per Enqueue and then filtered per-webhook by its field list.
type enrichedBooking struct {
	core                                    BookingPayload
	eventTypeName                           string
	hostName, hostEmail                     string
	attendeeID                              string
	attendeeName, attendeeEmail, attendeeTZ string
	answers                                 []calendlyAnswer
	locationType, updatedAt                 string
	seatLimit                               int
	hosts                                   []bookingHost
	guestEmails                             []string
	// inviteDelivery is who sent the booker's invite (calendar, calnode or none), read
	// from the booking row so every event carries it without each caller passing it.
	inviteDelivery string
}

// enrich loads the fields shared by both formats. Native deliveries can still use
// the fields that were loaded when enrichment fails.
func enrich(ctx context.Context, tx *sql.Tx, p BookingPayload) (enrichedBooking, error) {
	bd := enrichedBooking{core: p}
	if p.ID == "" {
		return bd, nil
	}
	bookingErr := tx.QueryRowContext(ctx, `
		SELECT COALESCE(et.name,''), COALESCE(u.name,''), COALESCE(u.email,''), b.invite_delivery,
		       COALESCE(b.location_type, ''), b.updated_at, et.seat_limit
		FROM bookings b
		JOIN event_types et ON et.id = b.event_type_id
		JOIN users u ON u.id = b.host_id
		WHERE b.id = ?`, p.ID).Scan(&bd.eventTypeName, &bd.hostName, &bd.hostEmail, &bd.inviteDelivery,
		&bd.locationType, &bd.updatedAt, &bd.seatLimit)

	attendeeErr := tx.QueryRowContext(ctx, `
		SELECT id, name, email, iana_timezone
		FROM booking_attendees WHERE booking_id = ? AND is_organizer = 1`, p.ID).
		Scan(&bd.attendeeID, &bd.attendeeName, &bd.attendeeEmail, &bd.attendeeTZ)

	answersErr := loadBookingAnswers(ctx, tx, &bd)
	return bd, errors.Join(bookingErr, attendeeErr, answersErr)
}

func loadBookingAnswers(ctx context.Context, tx *sql.Tx, bd *enrichedBooking) error {
	rows, err := tx.QueryContext(ctx, `
		SELECT q.label, ba.value, q.position
		FROM booking_answers ba
		JOIN event_type_questions q ON q.id = ba.question_id
		WHERE ba.booking_id = ?
		ORDER BY q.position, q.id`, bd.core.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var answer calendlyAnswer
		if err := rows.Scan(&answer.Question, &answer.Answer, &answer.Position); err != nil {
			return err
		}
		bd.answers = append(bd.answers, answer)
	}
	return rows.Err()
}

type bookingHost struct {
	id, name, email string
}

func enrichCalendly(ctx context.Context, tx *sql.Tx, bd *enrichedBooking) error {
	// Include the primary host even for bookings created before booking_hosts.
	rows, err := tx.QueryContext(ctx, `
		WITH booked AS (
			SELECT id, host_id FROM bookings WHERE id = ?
		), seats AS (
			SELECT host_id AS user_id FROM booked
			UNION
			SELECT bh.user_id FROM booking_hosts bh JOIN booked b ON b.id = bh.booking_id
		)
		SELECT u.id, u.name, u.email
		FROM seats JOIN users u ON u.id = seats.user_id
		ORDER BY (u.id = (SELECT host_id FROM booked)) DESC, u.name, u.id`, bd.core.ID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var host bookingHost
		if err := rows.Scan(&host.id, &host.name, &host.email); err != nil {
			rows.Close() // #nosec G104 -- returning the scan error
			return err
		}
		bd.hosts = append(bd.hosts, host)
	}
	rows.Close() // #nosec G104 -- rows.Err reports errors during iteration
	if err := rows.Err(); err != nil {
		return err
	}

	guests, err := tx.QueryContext(ctx, `
		SELECT email FROM booking_attendees WHERE booking_id = ? AND is_organizer = 0 ORDER BY id`, bd.core.ID)
	if err != nil {
		return err
	}
	defer guests.Close()
	for guests.Next() {
		var email string
		if err := guests.Scan(&email); err != nil {
			return err
		}
		bd.guestEmails = append(bd.guestEmails, email)
	}
	return guests.Err()
}

// buildData renders the "data" object containing only the requested field keys.
// The four optional booking fields are omitted when empty (matching the original
// payload's omitempty behaviour); everything else is always included when selected.
func buildData(bd enrichedBooking, fields []string) map[string]any {
	always := map[string]any{
		FieldID:            bd.core.ID,
		FieldStatus:        bd.core.Status,
		FieldStartAt:       bd.core.StartAt,
		FieldEndAt:         bd.core.EndAt,
		FieldCreatedAt:     bd.core.CreatedAt,
		FieldEventTypeSlug: bd.core.EventTypeSlug,
		FieldEventTypeName: bd.eventTypeName,
		FieldHostID:        bd.core.HostID,
		FieldHostName:      bd.hostName,
		FieldHostEmail:     bd.hostEmail,
		FieldAttendeeName:  bd.attendeeName,
		FieldAttendeeEmail: bd.attendeeEmail,
		FieldAttendeeTZ:    bd.attendeeTZ,
	}
	omitEmpty := map[string]string{
		FieldLocation:        bd.core.LocationValue,
		FieldCancelReason:    bd.core.CancellationReason,
		FieldPreviousStartAt: bd.core.PreviousStartAt,
		FieldPreviousEndAt:   bd.core.PreviousEndAt,
		FieldPaymentStatus:   bd.core.PaymentStatus,
		FieldCurrency:        bd.core.AmountPaidCurrency,
		FieldRSVPStatus:      bd.core.RSVPStatus,
		FieldInviteDelivery:  bd.inviteDelivery,
	}
	out := make(map[string]any, len(fields))
	for _, f := range fields {
		if f == FieldAnswers {
			answers := make([]map[string]string, 0, len(bd.answers))
			for _, answer := range bd.answers {
				answers = append(answers, map[string]string{"question": answer.Question, "answer": answer.Answer})
			}
			out[f] = answers
		} else if v, ok := always[f]; ok {
			out[f] = v
		} else if v, ok := omitEmpty[f]; ok && v != "" {
			out[f] = v
		} else if f == FieldAmountPaid && bd.core.AmountPaidCents > 0 {
			out[f] = bd.core.AmountPaidCents
		}
	}
	if bd.core.HoursBefore > 0 {
		out[FieldHoursBefore] = bd.core.HoursBefore
	}
	if bd.core.MinutesBefore > 0 {
		out[FieldMinutesBefore] = bd.core.MinutesBefore
	}
	if bd.core.AnswersPending {
		out[FieldAnswersPending] = true
	}
	if bd.core.NudgeNumber > 0 {
		out[FieldNudgeNumber] = bd.core.NudgeNumber
	}
	return out
}

// Enqueue finds active webhooks that subscribe to the booking and event,
// and creates a webhook_deliveries + jobs row pair for each. Failures are
// soft-errors (caller logs; a booking is already committed).
func (s *Service) Enqueue(ctx context.Context, event string, p BookingPayload) error {
	return s.enqueue(ctx, event, p, "")
}

// EnqueueOnce is Enqueue for an event that a retried job may raise more than once.
// Each delivery's ID is derived from the webhook ID and key instead of being random, and
// is inserted with ON CONFLICT DO NOTHING, so a second call with the same key creates neither
// a delivery nor a job for a webhook that already has one. The ID is also what receivers
// see in X-Calnode-Delivery, so it stays stable for them too.
func (s *Service) EnqueueOnce(ctx context.Context, event string, p BookingPayload, key string) error {
	if key == "" {
		return errors.New("webhook: EnqueueOnce needs a key")
	}
	return s.enqueue(ctx, event, p, key)
}

// deliveryIDFor derives a UUID-shaped delivery ID (version 5 bits, SHA-256 based) from
// the webhook and the caller's key, so it fits wherever a random delivery ID does.
func deliveryIDFor(webhookID, key string) string {
	sum := sha256.Sum256([]byte(webhookID + "\x00" + key))
	b := sum[:16]
	b[6] = (b[6] & 0x0f) | 0x50
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

type deliveryTarget struct {
	id, ownerID, format string
	fields              []string
	includeAnswers      bool
}

// The booking and subscription owner joins are shared by enqueue and delivery.
const calendlyBookingAccess = `(wh.user_id = b.host_id
	OR (u.is_admin = 1 AND wh.user_id = et.user_id)
	OR EXISTS (SELECT 1 FROM booking_hosts bh WHERE bh.booking_id = b.id AND bh.user_id = wh.user_id))`

const calendlyAnswersAccess = `(wh.user_id = b.host_id OR u.is_admin = 1 OR et.answers_in_host_email = 1)`

func deliveryTargets(ctx context.Context, tx *sql.Tx, event string, p BookingPayload) ([]deliveryTarget, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT wh.id, wh.user_id, wh.format, wh.events, wh.fields, wh.event_type_ids,
		       COALESCE(b.event_type_id, ''), COALESCE(`+calendlyAnswersAccess+`, 0)
		FROM webhooks wh
		JOIN users u ON u.id = wh.user_id
		LEFT JOIN bookings b ON b.id = ?
		LEFT JOIN event_types et ON et.id = b.event_type_id
		WHERE wh.is_active = 1 AND u.archived_at IS NULL AND (
			(wh.format = ? AND wh.user_id = ?)
			OR (wh.format = ? AND ? = ? AND `+calendlyBookingAccess+`)
		)`, p.ID, FormatCalnode, p.HostID, FormatCalendly, event, EventBookingCreated)
	if err != nil {
		return nil, fmt.Errorf("webhook: list for enqueue: %w", err)
	}
	defer rows.Close()

	var matching []deliveryTarget
	for rows.Next() {
		var target deliveryTarget
		var eventsJSON, eventTypeIDsJSON, eventTypeID string
		var fieldsJSON sql.NullString
		if err := rows.Scan(&target.id, &target.ownerID, &target.format, &eventsJSON, &fieldsJSON,
			&eventTypeIDsJSON, &eventTypeID, &target.includeAnswers); err != nil {
			return nil, fmt.Errorf("webhook: scan: %w", err)
		}
		if event == EventBookingCreated {
			calendly := target.format == FormatCalendly
			if calendly && p.AnswersPending || !calendly && p.LateAnswers {
				continue
			}
		}
		var events []string
		if err := json.Unmarshal([]byte(eventsJSON), &events); err != nil || !slices.Contains(events, event) {
			continue
		}
		var eventTypeIDs []string
		if err := json.Unmarshal([]byte(eventTypeIDsJSON), &eventTypeIDs); err != nil || eventTypeIDs == nil {
			continue
		}
		if len(eventTypeIDs) > 0 && (eventTypeID == "" || !slices.Contains(eventTypeIDs, eventTypeID)) {
			continue
		}
		if fieldsJSON.Valid && fieldsJSON.String != "" {
			_ = json.Unmarshal([]byte(fieldsJSON.String), &target.fields)
		}
		matching = append(matching, target)
	}
	return matching, rows.Err()
}

func (s *Service) enqueue(ctx context.Context, event string, p BookingPayload, key string) error {
	// Read the recipients and booking in the same transaction as the queue writes.
	// A concurrent deletion or ownership change cannot invalidate a selected target.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("webhook: begin tx: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck

	matching, err := deliveryTargets(ctx, tx, event, p)
	if err != nil || len(matching) == 0 {
		return err
	}

	bd, enrichErr := enrich(ctx, tx, p)
	isCalendly := func(target deliveryTarget) bool { return target.format == FormatCalendly }
	var calendlyErr error
	if slices.ContainsFunc(matching, isCalendly) {
		if enrichErr == nil {
			enrichErr = enrichCalendly(ctx, tx, &bd)
		}
		if enrichErr != nil {
			calendlyErr = fmt.Errorf("webhook: load Calendly booking data: %w", enrichErr)
			matching = slices.DeleteFunc(matching, isCalendly)
			if len(matching) == 0 {
				return calendlyErr
			}
		}
	}
	createdAt := time.Now().UTC().Format(time.RFC3339)

	// booking_id is a nullable FK; use NULL when empty so callers without a real
	// bookings row don't violate the constraint.
	var bookingIDArg any
	if p.ID != "" {
		bookingIDArg = p.ID
	}

	for _, wh := range matching {
		data := bd
		if wh.format == FormatCalendly && !wh.includeAnswers {
			data.answers = nil
		}
		deliveryEvent, envelope := renderPayload(wh.format, event, createdAt, wh.ownerID, data, wh.fields)
		payloadBytes, err := json.Marshal(envelope)
		if err != nil {
			return fmt.Errorf("webhook: marshal payload: %w", err)
		}

		deliveryID := uid.New()
		insert := `INSERT INTO webhook_deliveries (id, webhook_id, booking_id, event, payload, status)
			VALUES (?, ?, ?, ?, ?, 'pending')`
		if key != "" {
			deliveryID = deliveryIDFor(wh.id, key)
			insert += " ON CONFLICT (id) DO NOTHING"
		}
		jobID := uid.New()
		res, err := tx.ExecContext(ctx, insert, deliveryID, wh.id, bookingIDArg, deliveryEvent, string(payloadBytes))
		if err != nil {
			return fmt.Errorf("webhook: insert delivery: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("webhook: count inserted deliveries: %w", err)
		}
		if n == 0 {
			continue // EnqueueOnce: this webhook already has the delivery for key
		}
		jobPayload, _ := json.Marshal(map[string]string{"webhook_delivery_id": deliveryID})
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO jobs (id, type, payload, run_at)
			VALUES (?, 'webhook.deliver', ?, ?)`,
			jobID, string(jobPayload), createdAt); err != nil {
			return fmt.Errorf("webhook: insert job: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return calendlyErr
}

type PendingDelivery struct {
	Payload         string
	Event           string
	URL             string
	EncryptedSecret string
	CanSend         bool
}

// GetPendingDelivery rechecks access before the worker sends a queued payload.
// A missing or terminal delivery returns nil.
func (s *Service) GetPendingDelivery(ctx context.Context, id string) (*PendingDelivery, error) {
	var d PendingDelivery
	err := s.db.QueryRowContext(ctx, `
		SELECT d.payload, d.event, wh.url, wh.secret_enc,
		       wh.is_active = 1 AND u.archived_at IS NULL AND
		       (wh.format <> ? OR (
		          b.id IS NOT NULL AND `+calendlyBookingAccess+` AND
		          (`+calendlyAnswersAccess+` OR COALESCE(json_array_length(d.payload, '$.payload.questions_and_answers'), -1) = 0)
		       ))
		FROM webhook_deliveries d
		JOIN webhooks wh ON wh.id = d.webhook_id
		JOIN users u ON u.id = wh.user_id
		LEFT JOIN bookings b ON b.id = d.booking_id
		LEFT JOIN event_types et ON et.id = b.event_type_id
		WHERE d.id = ? AND d.status = 'pending'`, FormatCalendly, id).
		Scan(&d.Payload, &d.Event, &d.URL, &d.EncryptedSecret, &d.CanSend)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("webhook: fetch pending delivery: %w", err)
	}
	return &d, nil
}

// ListDeliveries returns the 50 most recent deliveries for a webhook.
func (s *Service) ListDeliveries(ctx context.Context, userID, webhookID string) ([]Delivery, error) {
	var ownerID string
	if err := s.db.QueryRowContext(ctx,
		`SELECT user_id FROM webhooks WHERE id = ?`, webhookID).Scan(&ownerID); err != nil {
		return nil, ErrNotFound
	}
	if ownerID != userID {
		return nil, ErrNotFound
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT id, COALESCE(booking_id,''), event, status,
		       response_status, attempt_count, last_attempted_at
		FROM webhook_deliveries WHERE webhook_id = ?
		ORDER BY rowid DESC LIMIT 50`, webhookID)
	if err != nil {
		return nil, fmt.Errorf("webhook: list deliveries: %w", err)
	}
	defer rows.Close()

	var out []Delivery
	for rows.Next() {
		var d Delivery
		var respStatus sql.NullInt64
		var lastAt sql.NullString
		if err := rows.Scan(&d.ID, &d.BookingID, &d.Event, &d.Status,
			&respStatus, &d.AttemptCount, &lastAt); err != nil {
			return nil, fmt.Errorf("webhook: scan delivery: %w", err)
		}
		d.WebhookID = webhookID
		if respStatus.Valid {
			v := int(respStatus.Int64)
			d.ResponseStatus = &v
		}
		if lastAt.Valid && lastAt.String != "" {
			s := lastAt.String
			d.LastAttemptedAt = &s
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// DecryptSecret decrypts the stored secret_enc for use by the worker when signing deliveries.
func (s *Service) DecryptSecret(encSecret string) ([]byte, error) {
	return s.decrypt(encSecret)
}

// Sign returns the HMAC-SHA256 signature header value for a payload.
func Sign(secret, payload []byte) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write(payload)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func (s *Service) encrypt(plaintext []byte) (string, error) {
	block, err := aes.NewCipher(s.key[:])
	if err != nil {
		return "", fmt.Errorf("webhook: cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("webhook: gcm: %w", err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("webhook: nonce: %w", err)
	}
	sealed := gcm.Seal(nonce, nonce, plaintext, nil)
	return base64.StdEncoding.EncodeToString(sealed), nil
}

func (s *Service) decrypt(encoded string) ([]byte, error) {
	b, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, fmt.Errorf("webhook: base64: %w", err)
	}
	block, err := aes.NewCipher(s.key[:])
	if err != nil {
		return nil, fmt.Errorf("webhook: cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("webhook: gcm: %w", err)
	}
	ns := gcm.NonceSize()
	if len(b) < ns {
		return nil, fmt.Errorf("webhook: ciphertext too short")
	}
	plain, err := gcm.Open(nil, b[:ns], b[ns:], nil)
	if err != nil {
		return nil, fmt.Errorf("webhook: decrypt: %w", err)
	}
	return plain, nil
}
