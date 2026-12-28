package handler

import (
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type mcpBookingAnswersOut struct {
	Items []answerJSON `json:"items"`
}

type mcpReassignBookingIn struct {
	BookingID string `json:"booking_id" jsonschema:"the booking ID returned by list_bookings or get_booking"`
	HostID    string `json:"host_id" jsonschema:"the new active host's user ID from list_members"`
}

func (h *Handler) registerMCPBookingManagementTools(s *mcp.Server) {
	addMCPManagementTool[getBookingIn, mcpBookingAnswersOut](h, s, &mcp.Tool{
		Name:        "get_booking_answers",
		Description: "Read the attendee's intake answers for a booking you are the primary host of. Workspace owners and admins can read any booking's answers.",
	}, http.MethodGet, h.GetBookingAnswers, func(in getBookingIn) mcpManagementRequest {
		return mcpManagementRequest{pathValues: map[string]string{"id": in.BookingID}}
	})

	addMCPManagementTool[mcpReassignBookingIn, bookingJSON](h, s, &mcp.Tool{
		Name:        "reassign_booking",
		Description: "Change the primary host of a booking to another active workspace member. Rejects overlapping bookings for the new host, updates calendar events, and sends notifications. Repeating the call with the current host has no additional effect. Requires a workspace owner or admin.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: true},
	}, http.MethodPost, h.ReassignBooking, func(in mcpReassignBookingIn) mcpManagementRequest {
		return mcpManagementRequest{
			pathValues: map[string]string{"id": in.BookingID},
			body:       map[string]string{"host_id": in.HostID},
		}
	})
}
