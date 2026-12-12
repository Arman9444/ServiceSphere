package server_test

// The OpenAPI document (api/openapi.yaml) and the Postman collection
// (api/postman_collection.json) are generated from the live router and the
// real Go request/response types, so they cannot drift from the code:
//
//	UPDATE_OPENAPI=1 TEST_DATABASE_URL=... go test ./internal/server -run TestOpenAPI
//
// Without UPDATE_OPENAPI the test only checks that every registered route is
// documented (CI runs this).

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/Arman9444/ServiceSphere/internal/ai/assistant"
	"github.com/Arman9444/ServiceSphere/internal/ai/bizai"
	"github.com/Arman9444/ServiceSphere/internal/ai/descgen"
	"github.com/Arman9444/ServiceSphere/internal/ai/eval"
	"github.com/Arman9444/ServiceSphere/internal/ai/rag"
	"github.com/Arman9444/ServiceSphere/internal/ai/reviewai"
	"github.com/Arman9444/ServiceSphere/internal/ai/supportai"
	"github.com/Arman9444/ServiceSphere/internal/analytics"
	"github.com/Arman9444/ServiceSphere/internal/audit"
	"github.com/Arman9444/ServiceSphere/internal/auth"
	"github.com/Arman9444/ServiceSphere/internal/booking"
	"github.com/Arman9444/ServiceSphere/internal/catalog"
	"github.com/Arman9444/ServiceSphere/internal/fraud"
	"github.com/Arman9444/ServiceSphere/internal/notification"
	"github.com/Arman9444/ServiceSphere/internal/ops"
	"github.com/Arman9444/ServiceSphere/internal/payment"
	"github.com/Arman9444/ServiceSphere/internal/provider"
	"github.com/Arman9444/ServiceSphere/internal/recommendation"
	"github.com/Arman9444/ServiceSphere/internal/review"
	"github.com/Arman9444/ServiceSphere/internal/search"
	"github.com/Arman9444/ServiceSphere/internal/server"
	"github.com/Arman9444/ServiceSphere/internal/support"
	"github.com/Arman9444/ServiceSphere/internal/user"
)

// ---------- endpoint catalogue ----------

// opSpec describes one endpoint. Request/response values are zero values of
// the real Go types; their JSON shape is derived by reflection.
type opSpec struct {
	Summary string
	Desc    string
	Req     any  // request body type (nil = none)
	Resp    any  // value inside {"data": ...}; nil = generic object
	List    bool // response is a paginated list: {"data": [Resp], "meta": {...}}
	Array   bool // response is a plain array: {"data": [Resp]}
	Status  int  // success status (default 200, or 204 when NoBody)
	NoBody  bool // success response has no body
	Query   []qp // query parameters
	Stream  bool // text/event-stream response
	Idem    bool // accepts Idempotency-Key
	Raw     bool // response is not wrapped in {"data": ...}
	Binary  bool // file download
}

type qp struct{ name, typ, desc string }

var page = []qp{{"page", "integer", "1-based page number"}, {"page_size", "integer", "items per page (max 100)"}}

func pg(extra ...qp) []qp { return append(append([]qp{}, extra...), page...) }

// in builds an inline object schema for anonymous request/response structs.
type in map[string]string

var catalogue = map[string]opSpec{
	// meta & health
	"GET /meta":             {Summary: "Public platform metadata (version, feature flags, AI engine)"},
	"GET /healthz":          {Summary: "Liveness probe", Resp: in{"status": "string"}},
	"GET /readyz":           {Summary: "Readiness probe (database reachable)", Resp: in{"status": "string"}},
	"GET /api/docs":         {Summary: "Interactive API documentation (HTML)", Raw: true},
	"GET /api/openapi.yaml": {Summary: "This OpenAPI document", Raw: true},
	"GET /uploads/*":        {Summary: "Public uploaded files (service images)", Binary: true},
	"HEAD /uploads/*":       {Summary: "Public uploaded file headers", Binary: true},

	// auth
	"POST /auth/register": {Summary: "Register a customer or provider account", Req: auth.RegisterInput{}, Resp: in{"user": "#User", "tokens": "#TokenPair", "refresh_token": "string"}, Status: 201,
		Desc: "Sets the ss_access, ss_refresh (HttpOnly) and ss_csrf cookies. refresh_token is only included in the body when the request carries `X-Client: api`."},
	"POST /auth/login": {Summary: "Log in", Req: in{"email": "string", "password": "string"}, Resp: in{"user": "#User", "tokens": "#TokenPair", "refresh_token": "string"},
		Desc: "Same cookies as register. Repeated failures lock the account temporarily."},
	"POST /auth/refresh":             {Summary: "Rotate the refresh token and issue a new access token", Req: in{"refresh_token": "string"}, Resp: auth.TokenPair{}, Desc: "Browsers send the ss_refresh cookie; API clients may send refresh_token in the body. Reusing a rotated token revokes the session."},
	"POST /auth/logout":              {Summary: "End the current session", NoBody: true},
	"POST /auth/logout-all":          {Summary: "End every session of this account", NoBody: true},
	"GET /auth/csrf":                 {Summary: "Issue a CSRF token (double-submit cookie)", Resp: in{"csrf_token": "string"}},
	"GET /auth/me":                   {Summary: "Current user and session", Resp: in{"user": "#User", "session_id": "uuid"}},
	"GET /auth/sessions":             {Summary: "List active sessions", Resp: auth.Session{}, Array: true},
	"DELETE /auth/sessions/{id}":     {Summary: "Revoke another session", NoBody: true},
	"POST /auth/verify-email":        {Summary: "Verify email with the token from the email", Req: in{"token": "string"}, Resp: in{"verified": "boolean"}},
	"POST /auth/resend-verification": {Summary: "Send the verification email again", NoBody: true},
	"POST /auth/forgot-password":     {Summary: "Request a password reset email (always 202, no account enumeration)", Req: in{"email": "string"}, NoBody: true, Status: 202},
	"POST /auth/reset-password":      {Summary: "Set a new password with a reset token", Req: in{"token": "string", "password": "string"}, Resp: in{"reset": "boolean"}},
	"POST /auth/change-password":     {Summary: "Change password (revokes other sessions)", Req: in{"current_password": "string", "new_password": "string"}, Resp: in{"changed": "boolean"}},

	// me
	"GET /me/profile":                  {Summary: "My profile", Resp: user.Profile{}},
	"PATCH /me/profile":                {Summary: "Update my profile", Req: user.UpdateInput{}, Resp: user.Profile{}},
	"POST /me/delete-account":          {Summary: "Delete my account (password required; personal data anonymised)", Req: in{"password": "string"}, NoBody: true},
	"GET /me/dashboard":                {Summary: "Customer dashboard (bookings, spend, categories)", Resp: analytics.CustomerDashboard{}},
	"GET /me/favorites":                {Summary: "My favourite services and providers", Resp: catalog.Favorites{}},
	"PUT /me/favorites/{kind}/{id}":    {Summary: "Add a favourite (kind = services | providers)", NoBody: true},
	"DELETE /me/favorites/{kind}/{id}": {Summary: "Remove a favourite", NoBody: true},
	"GET /me/notifications":            {Summary: "My notifications", Resp: notification.Notification{}, List: true, Query: pg(qp{"unread", "boolean", "only unread"})},
	"POST /me/notifications/{id}/read": {Summary: "Mark one notification read", NoBody: true},
	"POST /me/notifications/read-all":  {Summary: "Mark all notifications read", NoBody: true},
	"GET /me/notifications/stream":     {Summary: "Live notifications (server-sent events)", Stream: true},
	"GET /me/reviews":                  {Summary: "Reviews I wrote", Resp: review.Review{}, List: true, Query: page},
	"GET /me/search-history":           {Summary: "My recent searches"},
	"DELETE /me/search-history":        {Summary: "Clear my search history", NoBody: true},

	// discovery
	"GET /categories": {Summary: "Active service categories", Resp: catalog.Category{}, Array: true},
	"GET /services": {Summary: "Hybrid search (keywords + semantic vectors, fused with RRF)", Resp: search.Result{}, List: true,
		Desc: "meta also carries the parsed understanding of the query, the engine and whether filters were relaxed.",
		Query: pg(qp{"q", "string", "free text, English or Bangla, e.g. 'AC not cooling in Mirpur under 2000 taka'"},
			qp{"category", "string", "category slug"}, qp{"city", "string", ""}, qp{"location_type", "string", "on_site | in_store | remote"},
			qp{"min_price_cents", "integer", "poisha"}, qp{"max_price_cents", "integer", "poisha"}, qp{"min_rating", "number", "0-5"},
			qp{"provider_id", "string", "uuid"}, qp{"sort", "string", "relevance | popular | rating | price_asc | price_desc | newest"},
			qp{"mode", "string", "hybrid (default) | keyword | semantic"}, qp{"infer", "boolean", "false disables filter inference from the text"})},
	"GET /services/{idOrSlug}":          {Summary: "Service details", Resp: catalog.Listing{}},
	"GET /services/{id}/slots":          {Summary: "Bookable slots for one day (deterministic availability engine)", Resp: booking.DaySlots{}, Query: []qp{{"date", "string", "YYYY-MM-DD in the provider's timezone"}}},
	"GET /services/{id}/next-available": {Summary: "Next days with open slots", Resp: booking.DaySlots{}, Array: true, Query: []qp{{"days", "integer", "look-ahead window"}}},
	"GET /services/{id}/reviews":        {Summary: "Reviews of a service", Resp: review.Review{}, List: true, Query: pg(qp{"sort", "string", "newest | helpful | rating"})},
	"GET /search/suggest":               {Summary: "Autocomplete suggestions", Resp: search.Suggestions{}, Query: []qp{{"q", "string", ""}}},
	"GET /recommendations": {Summary: "Recommendations with reasons (hybrid: content, collaborative, popularity)", Resp: recommendation.Item{}, Array: true,
		Query: []qp{{"service_id", "string", "similar to this service"}, {"limit", "integer", ""}}},
	"POST /recommendations/events":        {Summary: "Record a view/click for recommendations", Req: in{"service_id": "uuid", "event": "string"}, NoBody: true},
	"GET /providers":                      {Summary: "Browse providers", Resp: provider.Profile{}, List: true, Query: pg(qp{"category", "string", ""}, qp{"min_rating", "number", ""}, qp{"sort", "string", ""})},
	"GET /providers/compare":              {Summary: "Compare providers side by side", Resp: provider.Profile{}, Array: true, Query: []qp{{"ids", "string", "comma-separated provider ids (2-4)"}}},
	"GET /providers/{idOrSlug}":           {Summary: "Provider profile", Resp: provider.Profile{}},
	"GET /providers/{id}/availability":    {Summary: "Provider weekly hours", Resp: in{"rules": "[]#WeeklyRule"}},
	"GET /providers/{id}/reviews":         {Summary: "Reviews of a provider", Resp: review.Review{}, List: true, Query: page},
	"GET /providers/{id}/review-insights": {Summary: "Review analysis: sentiment, aspects, strengths/weaknesses (AI or baseline)", Resp: reviewai.Insights{}},
	"GET /announcements":                  {Summary: "Active announcements for my role", Resp: ops.Announcement{}, Array: true},
	"POST /knowledge/ask": {Summary: "Help-centre question answering with citations (RAG)", Req: in{"question": "string"}, Resp: rag.Answer{},
		Desc: "Answers only from documents visible to the caller's role and cites them; found=false when the knowledge base does not cover the question. Rate limited."},

	// bookings
	"POST /bookings": {Summary: "Request a booking (customer)", Req: booking.CreateInput{}, Resp: booking.Booking{}, Status: 201, Idem: true,
		Desc: "409 slot_unavailable when the slot was taken (database exclusion constraint)."},
	"GET /bookings":                  {Summary: "My bookings (customers: own; providers: received; admins: all)", Resp: booking.Booking{}, List: true, Query: pg(qp{"status", "string", "comma-separated"}, qp{"from", "string", "RFC 3339"}, qp{"to", "string", "RFC 3339"}, qp{"q", "string", "reference, title or customer"})},
	"GET /bookings/{id}":             {Summary: "Booking details", Resp: booking.Booking{}},
	"GET /bookings/{id}/history":     {Summary: "Status history", Resp: booking.HistoryEntry{}, Array: true},
	"POST /bookings/{id}/status":     {Summary: "Move a booking through the state machine (accept, reject, start, complete)", Req: in{"status": "string", "reason": "string"}, Resp: booking.Booking{}},
	"POST /bookings/{id}/cancel":     {Summary: "Cancel (refund follows the published policy)", Req: in{"reason": "string"}, Resp: booking.Booking{}},
	"POST /bookings/{id}/reschedule": {Summary: "Reschedule a confirmed booking", Req: in{"starts_at": "date-time"}, Resp: booking.Booking{}},
	"POST /bookings/{id}/payments":   {Summary: "Start checkout for an accepted booking", Resp: payment.Payment{}, Status: 201, Idem: true},
	"GET /bookings/{id}/invoice":     {Summary: "Invoice", Resp: payment.Invoice{}},
	"POST /bookings/{id}/review":     {Summary: "Review a completed booking", Req: review.CreateInput{}, Resp: review.Review{}, Status: 201},
	"POST /bookings/{id}/dispute":    {Summary: "Open a dispute (in progress or within 7 days of completion)", Req: support.OpenDisputeInput{}, Resp: support.Dispute{}, Status: 201},

	// payments
	"GET /payments":                                      {Summary: "My payments", Resp: payment.Payment{}, List: true, Query: page},
	"GET /payments/{id}":                                 {Summary: "Payment details", Resp: payment.Payment{}},
	"GET /payments/sandbox/sessions/{session}":           {Summary: "Sandbox checkout session (test PSP)", Resp: payment.SandboxSession{}},
	"POST /payments/sandbox/sessions/{session}/complete": {Summary: "Finish sandbox checkout; the signed webhook is delivered asynchronously", Req: in{"outcome": "string"}, Resp: in{"status": "string"}, Status: 202},
	"POST /webhooks/payments/{gateway}": {Summary: "Payment gateway webhook (HMAC-signed, deduplicated)", Resp: in{"received": "boolean"},
		Desc: "Signature in X-Sandbox-Signature (sandbox) or Stripe-Signature (stripe). Invalid or stale signatures get 401."},

	// reviews
	"POST /reviews/{id}/response": {Summary: "Provider's public reply to a review", Req: in{"body": "string"}, Resp: review.Review{}},
	"POST /reviews/{id}/report":   {Summary: "Report a review for moderation", Req: in{"reason": "string"}, NoBody: true},

	// support & disputes
	"POST /support/tickets":               {Summary: "Open a support ticket (AI triage: category, urgency, duplicates)", Req: support.CreateTicketInput{}, Resp: support.Ticket{}, Status: 201},
	"GET /support/tickets":                {Summary: "My tickets", Resp: support.Ticket{}, List: true, Query: pg(qp{"status", "string", ""})},
	"GET /support/tickets/{id}":           {Summary: "Ticket thread (staff-only notes hidden)", Resp: support.Ticket{}},
	"POST /support/tickets/{id}/messages": {Summary: "Reply on my ticket", Req: in{"body": "string"}, Resp: support.Ticket{}},
	"GET /disputes":                       {Summary: "Disputes I'm part of", Resp: support.Dispute{}, List: true, Query: pg(qp{"status", "string", ""})},
	"GET /disputes/{id}":                  {Summary: "Dispute details", Resp: support.Dispute{}},
	"POST /disputes/{id}/response":        {Summary: "Provider's side of a dispute", Req: in{"body": "string"}, Resp: support.Dispute{}},

	// assistant
	"GET /assistant/conversations":         {Summary: "My assistant conversations", Resp: assistant.Conversation{}, List: true, Query: page},
	"POST /assistant/conversations":        {Summary: "Start a conversation", Req: in{"title": "string"}, Resp: assistant.Conversation{}, Status: 201},
	"GET /assistant/conversations/{id}":    {Summary: "Conversation with messages", Resp: assistant.Conversation{}},
	"DELETE /assistant/conversations/{id}": {Summary: "Delete a conversation", NoBody: true},
	"POST /assistant/conversations/{id}/messages": {Summary: "Send a message (JSON, or server-sent events with Accept: text/event-stream)", Req: in{"content": "string"}, Resp: assistant.Reply{},
		Desc: "SSE events: meta, tool, token, card, action, done, error. Bookings and cancellations are only proposed as actions; nothing changes until POST /assistant/actions/{id}/confirm. Rate limited."},
	"POST /assistant/actions/{id}/confirm": {Summary: "Confirm a proposed action (exactly once; re-validated by the booking engine)", Resp: assistant.ActionResult{},
		Desc: "409 action_already_confirmed / action_expired / slot_unavailable."},
	"POST /assistant/actions/{id}/cancel": {Summary: "Discard a proposed action", Resp: in{"status": "string"}},

	// provider workspace
	"GET /provider/profile":                           {Summary: "My provider profile", Resp: provider.Profile{}},
	"PATCH /provider/profile":                         {Summary: "Update my provider profile", Req: provider.UpdateInput{}, Resp: provider.Profile{}},
	"GET /provider/availability":                      {Summary: "Weekly hours and exceptions", Resp: in{"rules": "[]#WeeklyRule", "exceptions": "[]#Exception"}},
	"PUT /provider/availability":                      {Summary: "Replace weekly hours", Req: in{"rules": "[]#WeeklyRule"}, Resp: in{"rules": "[]#WeeklyRule"}},
	"POST /provider/availability/exceptions":          {Summary: "Add a day off / special hours", Req: provider.Exception{}, Resp: provider.Exception{}, Status: 201},
	"DELETE /provider/availability/exceptions/{id}":   {Summary: "Remove an exception", NoBody: true},
	"GET /provider/services":                          {Summary: "My services", Resp: catalog.Listing{}, Array: true},
	"POST /provider/services":                         {Summary: "Create a service (draft until submitted)", Req: catalog.ListingInput{}, Resp: catalog.Listing{}, Status: 201},
	"GET /provider/services/{id}":                     {Summary: "One of my services", Resp: catalog.Listing{}},
	"PATCH /provider/services/{id}":                   {Summary: "Update a service", Req: catalog.ListingInput{}, Resp: catalog.Listing{}},
	"DELETE /provider/services/{id}":                  {Summary: "Delete a service", NoBody: true},
	"POST /provider/services/{id}/images":             {Summary: "Upload an image (multipart: file, alt)", Resp: catalog.Image{}, Status: 201},
	"DELETE /provider/services/{id}/images/{imageId}": {Summary: "Delete an image", NoBody: true},
	"GET /provider/verification":                      {Summary: "My verification documents", Resp: provider.Document{}, Array: true},
	"POST /provider/verification":                     {Summary: "Upload a verification document (multipart: type, file)", Resp: provider.Document{}, Status: 201},
	"GET /provider/verification/{id}/file":            {Summary: "Download my document", Binary: true},
	"GET /provider/earnings":                          {Summary: "Earnings (net of platform fee)", Resp: payment.Earnings{}},
	"GET /provider/reviews":                           {Summary: "Reviews of my business", Resp: review.Review{}, List: true, Query: page},
	"GET /provider/dashboard":                         {Summary: "Provider dashboard KPIs", Resp: analytics.ProviderDashboard{}},
	"GET /provider/analytics":                         {Summary: "History, forecast (kept separate from actuals) and backtest", Resp: analytics.ProviderAnalytics{}, Query: []qp{{"weeks", "integer", "history window"}}},
	"GET /provider/insights":                          {Summary: "Business insights from my own data (AI or baseline rules)", Resp: bizai.Report{}},
	"POST /provider/insights/ask":                     {Summary: "Ask a question about my business (answers grounded in computed facts)", Req: in{"question": "string"}, Resp: bizai.Answer{}},
	"POST /provider/ai/service-description":           {Summary: "Draft a service description from given facts (never adds qualifications)", Req: descgen.Input{}, Resp: descgen.Output{}},

	// admin
	"GET /admin/dashboard":                         {Summary: "Platform KPIs", Resp: analytics.AdminDashboard{}},
	"GET /admin/forecast":                          {Summary: "Platform demand forecast", Resp: analytics.PlatformForecast{}, Query: []qp{{"weeks", "integer", "horizon 1-26"}}},
	"GET /admin/users":                             {Summary: "Users", Resp: user.AdminUser{}, List: true, Query: pg(qp{"q", "string", ""}, qp{"role", "string", ""}, qp{"status", "string", ""})},
	"GET /admin/users/{id}":                        {Summary: "User details", Resp: user.AdminUser{}},
	"PATCH /admin/users/{id}/status":               {Summary: "Suspend or reactivate a user (audited)", Req: in{"status": "string", "reason": "string"}, NoBody: true},
	"GET /admin/verifications":                     {Summary: "Provider verification queue", Resp: provider.PendingProvider{}, Array: true, Query: []qp{{"status", "string", ""}}},
	"GET /admin/verifications/documents/{id}/file": {Summary: "Download a verification document", Binary: true},
	"POST /admin/providers/{id}/verification":      {Summary: "Approve or reject a provider", Req: in{"decision": "string", "note": "string"}, NoBody: true},
	"GET /admin/categories":                        {Summary: "All categories including inactive", Resp: catalog.Category{}, Array: true},
	"POST /admin/categories":                       {Summary: "Create a category", Req: catalog.CategoryInput{}, Resp: catalog.Category{}, Status: 201},
	"PUT /admin/categories/{id}":                   {Summary: "Update a category", Req: catalog.CategoryInput{}, NoBody: true},
	"DELETE /admin/categories/{id}":                {Summary: "Delete a category", NoBody: true},
	"GET /admin/services":                          {Summary: "All services", Resp: catalog.Listing{}, List: true, Query: pg(qp{"q", "string", ""}, qp{"status", "string", ""})},
	"PATCH /admin/services/{id}/moderation":        {Summary: "Approve, reject or suspend a service", Req: in{"status": "string", "note": "string"}, NoBody: true},
	"GET /admin/bookings":                          {Summary: "All bookings", Resp: booking.Booking{}, List: true, Query: pg(qp{"status", "string", ""}, qp{"q", "string", ""})},
	"GET /admin/payments":                          {Summary: "Payments", Resp: payment.Payment{}, List: true, Query: pg(qp{"status", "string", ""})},
	"GET /admin/refunds":                           {Summary: "Refunds", Resp: payment.Refund{}, List: true, Query: pg(qp{"status", "string", ""})},
	"POST /admin/refunds/{id}/decision":            {Summary: "Approve or reject a refund request (human decision)", Req: in{"approve": "boolean", "note": "string"}, NoBody: true},
	"GET /admin/reviews":                           {Summary: "Reviews for moderation", Resp: review.Review{}, List: true, Query: pg(qp{"status", "string", ""}, qp{"reported", "boolean", ""})},
	"PATCH /admin/reviews/{id}/moderation":         {Summary: "Hide or restore a review", Req: in{"status": "string", "note": "string"}, Resp: review.Review{}},
	"GET /admin/tickets":                           {Summary: "Support queue", Resp: support.Ticket{}, List: true, Query: pg(qp{"status", "string", ""}, qp{"urgency", "string", ""}, qp{"category", "string", ""}, qp{"department", "string", ""}, qp{"q", "string", ""})},
	"GET /admin/tickets/{id}":                      {Summary: "Ticket with internal notes and AI triage panel", Resp: support.Ticket{}},
	"PATCH /admin/tickets/{id}":                    {Summary: "Correct triage, assign/unassign, change status", Req: support.TicketUpdate{}, Resp: support.Ticket{}},
	"POST /admin/tickets/{id}/messages":            {Summary: "Reply or add an internal note", Req: in{"body": "string", "internal": "boolean"}, Resp: support.Ticket{}},
	"POST /admin/tickets/{id}/suggest-reply":       {Summary: "AI draft reply for staff to edit (never sent automatically)", Resp: supportai.Draft{}},
	"GET /admin/disputes":                          {Summary: "Disputes", Resp: support.Dispute{}, List: true, Query: pg(qp{"status", "string", ""})},
	"GET /admin/disputes/{id}":                     {Summary: "Dispute with AI brief (advisory)", Resp: support.Dispute{}},
	"POST /admin/disputes/{id}/review":             {Summary: "Mark under review", Resp: support.Dispute{}},
	"POST /admin/disputes/{id}/resolution":         {Summary: "Decide a dispute (the only path to a dispute refund)", Req: support.ResolveInput{}, Resp: support.Dispute{}},
	"GET /admin/fraud/flags":                       {Summary: "Fraud/anomaly flags (explainable rules)", Resp: fraud.Flag{}, List: true, Query: pg(qp{"status", "string", "open (default) | dismissed | confirmed | all"}, qp{"severity", "string", ""})},
	"PATCH /admin/fraud/flags/{id}":                {Summary: "Dismiss or confirm a flag (note required; never changes the account)", Req: in{"status": "string", "note": "string"}, Resp: fraud.Flag{}},
	"POST /admin/fraud/scan":                       {Summary: "Queue a fraud scan", Resp: in{"job_id": "integer"}, Status: 202},
	"GET /admin/fraud/rules":                       {Summary: "Rule catalogue", Resp: fraud.Rule{}, Array: true},
	"GET /admin/knowledge/documents":               {Summary: "Knowledge base documents", Resp: rag.Document{}, List: true, Query: page},
	"POST /admin/knowledge/documents":              {Summary: "Add a document (chunked and embedded)", Req: rag.DocumentInput{}, Resp: rag.Document{}, Status: 201},
	"GET /admin/knowledge/documents/{id}":          {Summary: "Document", Resp: rag.Document{}},
	"PUT /admin/knowledge/documents/{id}":          {Summary: "Update a document (built-in documents are read-only)", Req: rag.DocumentInput{}, Resp: rag.Document{}},
	"DELETE /admin/knowledge/documents/{id}":       {Summary: "Delete a document", NoBody: true},
	"POST /admin/knowledge/documents/{id}/reindex": {Summary: "Re-chunk and re-embed one document", Resp: rag.Document{}},
	"POST /admin/knowledge/reindex":                {Summary: "Re-index all documents", NoBody: true, Status: 202},
	"POST /admin/knowledge/search":                 {Summary: "Debug retrieval: passages and coverage for a query", Req: in{"query": "string", "role": "string"}, Resp: in{"passages": "[]#Passage", "coverage": "number"}},
	"GET /admin/ai/overview":                       {Summary: "AI usage, costs, providers, sentiment, tool calls, latest eval", Resp: ops.Overview{}},
	"GET /admin/ai/settings":                       {Summary: "AI feature switches, quotas and budgets", Resp: ops.SettingsView{}},
	"PUT /admin/ai/settings":                       {Summary: "Update AI settings (validated, audited)", Req: ops.SettingsInput{}, Resp: ops.SettingsView{}},
	"GET /admin/ai/eval":                           {Summary: "Latest AI evaluation report", Resp: eval.Report{}},
	"POST /admin/ai/eval":                          {Summary: "Run the AI evaluation suites now", Resp: eval.Report{}},
	"GET /admin/audit-logs":                        {Summary: "Audit log", Resp: audit.Log{}, List: true, Query: pg(qp{"action", "string", ""}, qp{"entity_type", "string", ""}, qp{"entity_id", "string", ""}, qp{"actor_id", "string", ""})},
	"GET /admin/jobs":                              {Summary: "Background jobs", Resp: ops.Job{}, List: true, Query: pg(qp{"status", "string", "pending | running | done | failed | dead"}, qp{"kind", "string", ""})},
	"POST /admin/jobs/{id}/retry":                  {Summary: "Re-queue a failed or dead job", Resp: in{"id": "integer", "status": "string"}},
	"GET /admin/system":                            {Summary: "Database pool, queue, outbox lag, Redis, AI providers"},
	"GET /admin/announcements":                     {Summary: "Announcements", Resp: ops.Announcement{}, List: true, Query: page},
	"POST /admin/announcements":                    {Summary: "Create an announcement", Req: ops.AnnouncementInput{}, Resp: ops.Announcement{}, Status: 201},
	"PATCH /admin/announcements/{id}":              {Summary: "Update an announcement", Req: ops.AnnouncementInput{}, Resp: ops.Announcement{}},
	"DELETE /admin/announcements/{id}":             {Summary: "Delete an announcement", NoBody: true},
}

// ---------- route discovery ----------

type route struct{ Method, Path string }

func liveRoutes(t *testing.T) []route {
	e := newEnv(t)
	h, ok := server.New(e.app).(chi.Routes)
	if !ok {
		t.Fatal("router is not chi.Routes")
	}
	seen := map[route]bool{}
	var out []route
	_ = chi.Walk(h, func(method, path string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		path = strings.TrimPrefix(path, "/api/v1")
		if len(path) > 1 {
			path = strings.TrimSuffix(path, "/")
		}
		r := route{method, path}
		if !seen[r] {
			seen[r] = true
			out = append(out, r)
		}
		return nil
	})
	sort.Slice(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return out[i].Method < out[j].Method
	})
	return out
}

func TestOpenAPI(t *testing.T) {
	routes := liveRoutes(t)
	var missing []string
	for _, r := range routes {
		if _, ok := catalogue[r.Method+" "+r.Path]; !ok {
			missing = append(missing, r.Method+" "+r.Path)
		}
	}
	live := map[string]bool{}
	for _, r := range routes {
		live[r.Method+" "+r.Path] = true
	}
	var stale []string
	for k := range catalogue {
		if !live[k] {
			stale = append(stale, k)
		}
	}
	sort.Strings(stale)
	if len(missing) > 0 || len(stale) > 0 {
		t.Fatalf("OpenAPI catalogue out of date.\nundocumented routes:\n  %s\ndocumented but not registered:\n  %s",
			strings.Join(missing, "\n  "), strings.Join(stale, "\n  "))
	}
	spec := buildSpec(routes)
	specYAML := toYAML(spec)
	postman := buildPostman(spec)
	if os.Getenv("UPDATE_OPENAPI") != "" {
		if err := os.WriteFile("../../api/openapi.yaml", specYAML, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile("../../api/postman_collection.json", postman, 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("wrote api/openapi.yaml (%d operations) and api/postman_collection.json", len(routes))
		return
	}
	cur, err := os.ReadFile("../../api/openapi.yaml")
	if err != nil || !bytes.Equal(bytes.ReplaceAll(cur, []byte("\r\n"), []byte("\n")), specYAML) {
		t.Fatal("api/openapi.yaml is stale: run UPDATE_OPENAPI=1 go test ./internal/server -run TestOpenAPI")
	}
}

// ---------- spec building ----------

// kv is an ordered map entry so the YAML keeps a readable key order.
type kv struct {
	K string
	V any
}
type omap []kv

func (m *omap) set(k string, v any) { *m = append(*m, kv{k, v}) }

type gen struct {
	schemas map[string]omap
	names   map[reflect.Type]string
	used    map[string]reflect.Type
}

var (
	timeType = reflect.TypeOf(time.Time{})
	uuidType = reflect.TypeOf(uuid.UUID{})
	rawType  = reflect.TypeOf(json.RawMessage{})
)

func (g *gen) name(t reflect.Type) string {
	if n, ok := g.names[t]; ok {
		return n
	}
	n := t.Name()
	if prev, ok := g.used[n]; ok && prev != t {
		pkg := t.PkgPath()[strings.LastIndex(t.PkgPath(), "/")+1:]
		n = strings.ToUpper(pkg[:1]) + pkg[1:] + n
	}
	g.used[n] = t
	g.names[t] = n
	return n
}

func (g *gen) schema(t reflect.Type) omap {
	var s omap
	nullable := false
	for t.Kind() == reflect.Pointer {
		t, nullable = t.Elem(), true
	}
	prim := func(typ, format string) omap {
		var m omap
		if nullable {
			m.set("type", []string{typ, "null"})
		} else {
			m.set("type", typ)
		}
		if format != "" {
			m.set("format", format)
		}
		return m
	}
	switch {
	case t == timeType:
		return prim("string", "date-time")
	case t == uuidType:
		return prim("string", "uuid")
	case t == rawType || t.Kind() == reflect.Interface:
		return omap{{"description", "any JSON value"}}
	}
	switch t.Kind() {
	case reflect.String:
		return prim("string", "")
	case reflect.Bool:
		return prim("boolean", "")
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		f := ""
		if t.Kind() == reflect.Int64 {
			f = "int64"
		}
		return prim("integer", f)
	case reflect.Float32, reflect.Float64:
		return prim("number", "")
	case reflect.Slice, reflect.Array:
		if t.Elem().Kind() == reflect.Uint8 {
			return prim("string", "byte")
		}
		s.set("type", "array")
		s.set("items", g.schema(t.Elem()))
		return s
	case reflect.Map:
		s.set("type", "object")
		s.set("additionalProperties", g.schema(t.Elem()))
		return s
	case reflect.Struct:
		if t.Name() == "" {
			return g.object(t)
		}
		n := g.name(t)
		if _, ok := g.schemas[n]; !ok {
			g.schemas[n] = nil // reserve (recursion)
			g.schemas[n] = g.object(t)
		}
		ref := omap{{"$ref", "#/components/schemas/" + n}}
		if nullable {
			return omap{{"anyOf", []any{ref, omap{{"type", "null"}}}}}
		}
		return ref
	}
	return omap{{"description", "any JSON value"}}
}

func (g *gen) object(t reflect.Type) omap {
	props := omap{}
	var walk func(t reflect.Type)
	walk = func(t reflect.Type) {
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			tag := f.Tag.Get("json")
			if tag == "-" || (!f.IsExported() && !f.Anonymous) {
				continue
			}
			name := strings.Split(tag, ",")[0]
			if f.Anonymous && name == "" {
				ft := f.Type
				if ft.Kind() == reflect.Pointer {
					ft = ft.Elem()
				}
				if ft.Kind() == reflect.Struct {
					walk(ft)
					continue
				}
			}
			if !f.IsExported() {
				continue
			}
			if name == "" {
				name = f.Name
			}
			s := g.schema(f.Type)
			if strings.HasSuffix(name, "_cents") && len(s) > 0 && s[0].K == "type" {
				s.set("description", "money in poisha (1/100 BDT)")
			}
			props.set(name, s)
		}
	}
	walk(t)
	var o omap
	o.set("type", "object")
	o.set("properties", props)
	return o
}

// inline converts the in{} shorthand: "string", "boolean", "integer", "number",
// "uuid", "date-time", "#Type" (component) and "[]..." arrays.
func (g *gen) inline(m in) omap {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	props := omap{}
	for _, k := range keys {
		props.set(k, g.short(m[k]))
	}
	return omap{{"type", "object"}, {"properties", props}}
}

func (g *gen) short(s string) omap {
	switch {
	case strings.HasPrefix(s, "[]"):
		return omap{{"type", "array"}, {"items", g.short(s[2:])}}
	case strings.HasPrefix(s, "#"):
		return omap{{"$ref", "#/components/schemas/" + s[1:]}}
	case s == "uuid":
		return omap{{"type", "string"}, {"format", "uuid"}}
	case s == "date-time":
		return omap{{"type", "string"}, {"format", "date-time"}}
	}
	return omap{{"type", s}}
}

func (g *gen) body(v any) omap {
	if m, ok := v.(in); ok {
		return g.inline(m)
	}
	return g.schema(reflect.TypeOf(v))
}

var pathParam = regexp.MustCompile(`\{([^}]+)\}`)

func tagFor(path string) string {
	seg := strings.Split(strings.TrimPrefix(path, "/"), "/")
	switch seg[0] {
	case "admin":
		if len(seg) > 1 {
			return "Admin · " + strings.ReplaceAll(seg[1], "-", " ")
		}
	case "provider":
		return "Provider workspace"
	case "me":
		return "Me"
	case "healthz", "readyz", "meta", "api", "uploads":
		return "Platform"
	case "services", "categories", "search", "recommendations", "providers":
		return "Discovery"
	case "webhooks", "payments":
		return "Payments"
	case "support", "disputes":
		return "Support"
	case "knowledge", "announcements":
		return "Help & announcements"
	}
	return strings.ToUpper(seg[0][:1]) + seg[0][1:]
}

// access returns who may call a route, mirroring internal/server/router.go.
func access(method, path string) string {
	switch {
	case strings.HasPrefix(path, "/admin"):
		return "admin"
	case strings.HasPrefix(path, "/provider/"), path == "/provider":
		return "provider"
	case strings.HasPrefix(path, "/assistant"), strings.HasPrefix(path, "/me/favorites"), path == "/me/dashboard", path == "/me/reviews",
		method == "POST" && (path == "/bookings" || strings.HasSuffix(path, "/payments") || strings.HasSuffix(path, "/review") || strings.HasSuffix(path, "/dispute")):
		return "customer"
	case strings.HasPrefix(path, "/me"), strings.HasPrefix(path, "/bookings"), strings.HasPrefix(path, "/payments"), strings.HasPrefix(path, "/support"),
		strings.HasPrefix(path, "/disputes"), strings.HasPrefix(path, "/reviews/"),
		path == "/auth/logout", path == "/auth/logout-all", path == "/auth/me", strings.HasPrefix(path, "/auth/sessions"),
		path == "/auth/change-password", path == "/auth/resend-verification":
		return "authenticated"
	}
	return "public"
}

func buildSpec(routes []route) omap {
	g := &gen{schemas: map[string]omap{}, names: map[reflect.Type]string{}, used: map[string]reflect.Type{}}
	// Pre-register types referenced by name from in{} shorthands.
	for _, v := range []any{auth.User{}, auth.TokenPair{}, provider.WeeklyRule{}, provider.Exception{}, rag.Passage{}} {
		g.schema(reflect.TypeOf(v))
	}
	errSchema := omap{{"type", "object"}, {"properties", omap{{"error", omap{{"type", "object"}, {"properties", omap{
		{"code", omap{{"type", "string"}, {"description", "stable machine-readable code, e.g. slot_unavailable"}}},
		{"message", omap{{"type", "string"}}},
		{"fields", omap{{"type", "object"}, {"additionalProperties", omap{{"type", "string"}}}, {"description", "validation errors by field"}}},
		{"request_id", omap{{"type", "string"}}},
	}}}}}}}
	metaSchema := omap{{"type", "object"}, {"properties", omap{{"page", omap{{"type", "integer"}}}, {"page_size", omap{{"type", "integer"}}}, {"total", omap{{"type", "integer"}}}}}}

	paths := omap{}
	byPath := map[string]omap{}
	var order []string
	tags := map[string]bool{}
	for _, r := range routes {
		op := catalogue[r.Method+" "+r.Path]
		oaPath := r.Path
		if oaPath == "/uploads/*" {
			oaPath = "/uploads/{file}"
		}
		full := oaPath
		if !strings.HasPrefix(r.Path, "/healthz") && !strings.HasPrefix(r.Path, "/readyz") && !strings.HasPrefix(r.Path, "/api/") && !strings.HasPrefix(r.Path, "/uploads") {
			full = "/api/v1" + oaPath
		}
		if _, ok := byPath[full]; !ok {
			order = append(order, full)
		}
		var o omap
		tag := tagFor(r.Path)
		tags[tag] = true
		o.set("tags", []string{tag})
		o.set("summary", op.Summary)
		who := access(r.Method, r.Path)
		desc := op.Desc
		switch who {
		case "public":
		case "authenticated":
			desc = strings.TrimSpace("Requires a signed-in user. " + desc)
		default:
			desc = strings.TrimSpace("Requires role: " + who + ". " + desc)
		}
		if who != "public" && r.Method != "GET" && r.Method != "HEAD" {
			desc += " Cookie-authenticated writes must send X-CSRF-Token equal to the ss_csrf cookie."
		}
		if desc != "" {
			o.set("description", strings.TrimSpace(desc))
		}
		o.set("operationId", opID(r.Method, r.Path))
		var params []any
		for _, m := range pathParam.FindAllStringSubmatch(oaPath, -1) {
			p := omap{{"name", m[1]}, {"in", "path"}, {"required", true}}
			sch := omap{{"type", "string"}}
			if m[1] == "id" || strings.HasSuffix(m[1], "Id") {
				sch.set("format", "uuid")
				if strings.HasPrefix(r.Path, "/admin/jobs") || strings.Contains(r.Path, "/notifications/") {
					sch = omap{{"type", "string"}}
				}
			}
			if m[1] == "kind" {
				sch.set("enum", []string{"services", "providers"})
			}
			if m[1] == "gateway" {
				sch.set("enum", []string{"sandbox", "stripe"})
			}
			p.set("schema", sch)
			params = append(params, p)
		}
		for _, q := range op.Query {
			p := omap{{"name", q.name}, {"in", "query"}, {"schema", omap{{"type", q.typ}}}}
			if q.desc != "" {
				p.set("description", q.desc)
			}
			params = append(params, p)
		}
		if op.Idem {
			params = append(params, omap{{"name", "Idempotency-Key"}, {"in", "header"}, {"required", false}, {"schema", omap{{"type", "string"}}},
				{"description", "Replaying the same key returns the first response; reusing it with a different body is rejected."}})
		}
		if len(params) > 0 {
			o.set("parameters", params)
		}
		if op.Req != nil {
			o.set("requestBody", omap{{"required", true}, {"content", omap{{"application/json", omap{{"schema", g.body(op.Req)}}}}}})
		}
		status := op.Status
		if status == 0 {
			status = 200
			if op.NoBody {
				status = 204
			}
		}
		resp := omap{{"description", http.StatusText(status)}}
		switch {
		case op.Stream:
			resp.set("content", omap{{"text/event-stream", omap{{"schema", omap{{"type", "string"}}}}}})
		case op.Binary:
			resp.set("content", omap{{"application/octet-stream", omap{{"schema", omap{{"type", "string"}, {"format", "binary"}}}}}})
		case op.Raw:
			resp.set("content", omap{{"text/plain", omap{{"schema", omap{{"type", "string"}}}}}})
		case op.NoBody:
		default:
			var data omap
			if op.Resp == nil {
				data = omap{{"type", "object"}, {"description", "see the handler for the exact shape"}}
			} else {
				data = g.body(op.Resp)
			}
			if op.List || op.Array {
				data = omap{{"type", "array"}, {"items", data}}
			}
			env := omap{{"data", data}}
			if op.List {
				env.set("meta", omap{{"$ref", "#/components/schemas/PageMeta"}})
			}
			resp.set("content", omap{{"application/json", omap{{"schema", omap{{"type", "object"}, {"properties", env}}}}}})
		}
		responses := omap{{strconv.Itoa(status), resp}}
		if !op.Raw && !op.Binary {
			responses.set("default", omap{{"$ref", "#/components/responses/Error"}})
		}
		o.set("responses", responses)
		if who == "public" {
			o.set("security", []any{})
		}
		byPath[full] = append(byPath[full], kv{strings.ToLower(r.Method), o})
	}
	for _, p := range order {
		paths.set(p, byPath[p])
	}

	names := make([]string, 0, len(g.schemas))
	for n := range g.schemas {
		names = append(names, n)
	}
	sort.Strings(names)
	schemas := omap{{"Error", errSchema}, {"PageMeta", metaSchema}}
	for _, n := range names {
		schemas.set(n, g.schemas[n])
	}
	tagList := make([]string, 0, len(tags))
	for t := range tags {
		tagList = append(tagList, t)
	}
	sort.Strings(tagList)
	var tagObjs []any
	for _, t := range tagList {
		tagObjs = append(tagObjs, omap{{"name", t}})
	}

	return omap{
		{"openapi", "3.1.0"},
		{"info", omap{
			{"title", "ServiceSphere API"},
			{"version", "1.0.0"},
			{"description", "AI-powered service booking platform. Generated from the live router and Go types by internal/server/openapi_test.go — do not edit by hand.\n\n" +
				"Responses are wrapped: `{\"data\": ...}` (lists add `\"meta\": {page, page_size, total}`); errors are `{\"error\": {code, message, fields, request_id}}`.\n\n" +
				"Authentication: browsers use HttpOnly cookies (ss_access, ss_refresh) plus the double-submit CSRF header X-CSRF-Token = ss_csrf cookie on writes. " +
				"Other clients may send `Authorization: Bearer <access_token>` (no CSRF needed) and `X-Client: api` on login to receive the refresh token in the body.\n\n" +
				"Every AI response carries `engine`: `llm` when a model provider answered, `baseline` when the deterministic fallback did."},
		}},
		{"servers", []any{omap{{"url", "http://localhost:8080"}, {"description", "local development"}}}},
		{"tags", tagObjs},
		{"security", []any{omap{{"cookieAuth", []string{}}}, omap{{"bearerAuth", []string{}}}}},
		{"paths", paths},
		{"components", omap{
			{"securitySchemes", omap{
				{"cookieAuth", omap{{"type", "apiKey"}, {"in", "cookie"}, {"name", "ss_access"}}},
				{"bearerAuth", omap{{"type", "http"}, {"scheme", "bearer"}, {"bearerFormat", "JWT"}}},
			}},
			{"responses", omap{{"Error", omap{{"description", "Error (400 validation, 401, 403, 404, 409 conflict, 422, 429 rate limited, 5xx)"},
				{"content", omap{{"application/json", omap{{"schema", omap{{"$ref", "#/components/schemas/Error"}}}}}}}}}}},
			{"schemas", schemas},
		}},
	}
}

func opID(method, path string) string {
	var b strings.Builder
	b.WriteString(strings.ToLower(method))
	for _, part := range strings.FieldsFunc(path, func(r rune) bool { return r == '/' || r == '-' || r == '{' || r == '}' || r == '*' || r == '.' }) {
		b.WriteString(strings.ToUpper(part[:1]) + part[1:])
	}
	return b.String()
}

// ---------- tiny YAML emitter (keys in insertion order) ----------

func toYAML(v any) []byte {
	var b bytes.Buffer
	emit(&b, v, 0, false)
	return b.Bytes()
}

func scalar(v any) string {
	switch x := v.(type) {
	case string:
		if x == "" || strings.ContainsAny(x, ":#{}[],&*!|>'\"%@`\n") || strings.TrimSpace(x) != x ||
			x == "true" || x == "false" || x == "null" || x == "yes" || x == "no" {
			b, _ := json.Marshal(x)
			return string(b)
		}
		if _, err := strconv.ParseFloat(x, 64); err == nil {
			return strconv.Quote(x)
		}
		return x
	case bool:
		return strconv.FormatBool(x)
	case int:
		return strconv.Itoa(x)
	}
	return fmt.Sprint(v)
}

func emit(b *bytes.Buffer, v any, indent int, inList bool) {
	pad := strings.Repeat("  ", indent)
	switch x := v.(type) {
	case omap:
		if len(x) == 0 {
			b.WriteString(" {}\n")
			return
		}
		for i, e := range x {
			if !(inList && i == 0) {
				b.WriteString(pad)
			}
			b.WriteString(scalar(e.K) + ":")
			writeValue(b, e.V, indent+1)
		}
	case []any:
		if len(x) == 0 {
			b.WriteString(" []\n")
			return
		}
		for _, e := range x {
			b.WriteString(pad + "- ")
			if m, ok := e.(omap); ok && len(m) > 0 {
				emit(b, m, indent+1, true)
			} else {
				b.WriteString(strings.TrimSpace(valueInline(e)) + "\n")
			}
		}
	}
}

func valueInline(v any) string {
	switch x := v.(type) {
	case []string:
		parts := make([]string, len(x))
		for i, s := range x {
			parts[i] = scalar(s)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case omap:
		if len(x) == 0 {
			return "{}"
		}
	case []any:
		if len(x) == 0 {
			return "[]"
		}
	}
	return scalar(v)
}

func writeValue(b *bytes.Buffer, v any, indent int) {
	switch x := v.(type) {
	case omap:
		if len(x) == 0 {
			b.WriteString(" {}\n")
			return
		}
		b.WriteString("\n")
		emit(b, x, indent, false)
	case []any:
		if len(x) == 0 {
			b.WriteString(" []\n")
			return
		}
		b.WriteString("\n")
		emit(b, x, indent, false)
	default:
		b.WriteString(" " + valueInline(v) + "\n")
	}
}

// ---------- Postman collection ----------

func buildPostman(spec omap) []byte {
	get := func(m omap, k string) any {
		for _, e := range m {
			if e.K == k {
				return e.V
			}
		}
		return nil
	}
	folders := map[string][]any{}
	var folderOrder []string
	paths := get(spec, "paths").(omap)
	for _, p := range paths {
		for _, mo := range p.V.(omap) {
			o := mo.V.(omap)
			tag := get(o, "tags").([]string)[0]
			if _, ok := folders[tag]; !ok {
				folderOrder = append(folderOrder, tag)
			}
			url := "{{baseUrl}}" + pathParam.ReplaceAllString(p.K, ":$1")
			headers := []any{map[string]string{"key": "Content-Type", "value": "application/json"}}
			if mo.K != "get" {
				headers = append(headers, map[string]string{"key": "X-CSRF-Token", "value": "{{csrfToken}}"})
			}
			req := map[string]any{"method": strings.ToUpper(mo.K), "header": headers, "url": url}
			if d, ok := get(o, "description").(string); ok {
				req["description"] = d
			}
			if rb := get(o, "requestBody"); rb != nil {
				req["body"] = map[string]any{"mode": "raw", "raw": exampleBody(rb.(omap), spec), "options": map[string]any{"raw": map[string]string{"language": "json"}}}
			}
			folders[tag] = append(folders[tag], map[string]any{"name": get(o, "summary"), "request": req})
		}
	}
	var items []any
	for _, f := range folderOrder {
		items = append(items, map[string]any{"name": f, "item": folders[f]})
	}
	coll := map[string]any{
		"info": map[string]any{
			"name":        "ServiceSphere API",
			"schema":      "https://schema.getpostman.com/json/collection/v2.1.0/collection.json",
			"description": "Generated from api/openapi.yaml. Log in first (Auth › Log in): Postman stores the cookies; copy the ss_csrf cookie value into the csrfToken variable for writes. Demo accounts are created by `go run ./cmd/seed` (see README).",
		},
		"variable": []any{
			map[string]string{"key": "baseUrl", "value": "http://localhost:8080"},
			map[string]string{"key": "csrfToken", "value": ""},
		},
		"item": items,
	}
	out, _ := json.MarshalIndent(coll, "", "  ")
	return append(out, '\n')
}

// exampleBody renders a JSON skeleton of the request schema.
func exampleBody(rb omap, spec omap) string {
	find := func(m omap, k string) any {
		for _, e := range m {
			if e.K == k {
				return e.V
			}
		}
		return nil
	}
	schemas := find(find(spec, "components").(omap), "schemas").(omap)
	var ex func(s omap, depth int) any
	ex = func(s omap, depth int) any {
		if ref, ok := find(s, "$ref").(string); ok {
			if depth > 3 {
				return map[string]any{}
			}
			return ex(find(schemas, strings.TrimPrefix(ref, "#/components/schemas/")).(omap), depth+1)
		}
		typ := find(s, "type")
		if ts, ok := typ.([]string); ok {
			typ = ts[0]
		}
		switch typ {
		case "object":
			out := map[string]any{}
			if props, ok := find(s, "properties").(omap); ok {
				for _, p := range props {
					out[p.K] = ex(p.V.(omap), depth+1)
				}
			}
			return out
		case "array":
			if it, ok := find(s, "items").(omap); ok {
				return []any{ex(it, depth+1)}
			}
			return []any{}
		case "integer", "number":
			return 0
		case "boolean":
			return false
		case "string":
			switch find(s, "format") {
			case "uuid":
				return "00000000-0000-0000-0000-000000000000"
			case "date-time":
				return "2026-12-20T10:00:00+06:00"
			}
			return ""
		}
		return nil
	}
	schema := find(find(find(rb, "content").(omap), "application/json").(omap), "schema").(omap)
	b, _ := json.MarshalIndent(ex(schema, 0), "", "  ")
	return string(b)
}
