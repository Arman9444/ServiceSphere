/**
 * API types — mirrors the Go structs' `json` tags (see docs/api/API_CONTRACT.md).
 * Section 1 types were confirmed against the live dev API; section 2 types follow
 * the binding contract shapes and may arrive later.
 */

export type UUID = string;
export type ISODate = string; // RFC 3339 timestamp
export type Role = "customer" | "provider" | "admin";
export type Engine = "llm" | "baseline";

export interface Meta {
  page?: number;
  page_size?: number;
  total?: number;
  unread?: number;
  [key: string]: unknown;
}

export interface Envelope<T> {
  data: T;
  meta?: Meta;
}

export interface ApiErrorBody {
  error: {
    code: string;
    message: string;
    fields?: Record<string, string>;
    request_id?: string;
  };
}

// ───────────────────────── Auth / users ─────────────────────────

/** `user` from /auth/login, /auth/register, /auth/me (internal/auth). */
export interface AuthUser {
  id: UUID;
  email: string;
  role: Role;
  status: "active" | "suspended" | "deleted" | string;
  full_name: string;
  phone: string | null;
  avatar_url: string | null;
  email_verified_at: ISODate | null;
  last_login_at: ISODate | null;
  created_at: ISODate;
}

export interface MeResponse {
  user: AuthUser;
  session_id: UUID;
}

export interface Session {
  id: UUID;
  user_agent: string;
  ip: string;
  created_at: ISODate;
  last_seen_at: ISODate;
  expires_at: ISODate;
  current: boolean;
}

/** /me/profile (internal/user Profile) */
export interface UserProfile {
  id: UUID;
  email: string;
  role: Role;
  status: string;
  full_name: string;
  phone: string | null;
  avatar_url: string | null;
  email_verified: boolean;
  city: string;
  address: string;
  preferred_language: "en" | "bn";
  provider_id?: UUID;
  created_at: ISODate;
}

/** /admin/users list item (internal/user AdminUser) */
export interface AdminUser {
  id: UUID;
  email: string;
  full_name: string;
  role: Role;
  status: string;
  email_verified: boolean;
  last_login_at: ISODate | null;
  created_at: ISODate;
  booking_count: number;
  open_flags: number;
}

// ───────────────────────── Catalog ─────────────────────────

export interface Category {
  id: UUID;
  parent_id: UUID | null;
  slug: string;
  name: string;
  name_bn: string;
  description: string;
  icon: string;
  keywords: string[];
  sort_order: number;
  is_active: boolean;
  service_count: number;
}

export interface ListingImage {
  id: UUID;
  url: string;
  alt_text: string;
}

export type PriceType = "fixed" | "starting_at" | "hourly";
/** Real values accepted by the Go handler (the contract's search filter names differ). */
export type LocationType = "on_site" | "in_store" | "remote";
export type ListingStatus = "draft" | "active" | "paused" | "suspended";

export interface Relevance {
  score: number;
  matched: string[];
  reasons: string[];
}

export interface Listing {
  id: UUID;
  provider_id: UUID;
  provider_name: string;
  provider_slug: string;
  provider_rating: number;
  provider_verified: boolean;
  provider_timezone: string;
  category_id: UUID;
  category_name: string;
  category_slug: string;
  title: string;
  slug: string;
  description: string;
  price_cents: number;
  price_type: PriceType;
  currency: string;
  duration_minutes: number;
  location_type: LocationType;
  city: string;
  tags: string[];
  status: ListingStatus;
  moderation_note?: string | null;
  seo_title: string;
  seo_description: string;
  rating_avg: number;
  rating_count: number;
  booking_count: number;
  images: ListingImage[];
  created_at: ISODate;
  updated_at: ISODate;
  relevance?: Relevance | null;
}

export interface ListingInput {
  category_id?: UUID;
  title?: string;
  description?: string;
  price_cents?: number;
  price_type?: PriceType;
  duration_minutes?: number;
  location_type?: LocationType;
  city?: string;
  tags?: string[];
  status?: "draft" | "active" | "paused";
  seo_title?: string;
  seo_description?: string;
}

export interface Favorites {
  services: Listing[];
  providers: ProviderProfile[];
}

// ───────────────────────── Providers ─────────────────────────

export type VerificationStatus = "unverified" | "pending" | "approved" | "rejected" | string;

export interface ProviderProfile {
  id: UUID;
  user_id: UUID;
  business_name: string;
  slug: string;
  bio: string;
  city: string;
  service_areas: string[];
  years_experience: number;
  timezone: string;
  verification_status: VerificationStatus;
  verified_at: ISODate | null;
  rating_avg: number;
  rating_count: number;
  completed_bookings: number;
  min_notice_minutes: number;
  booking_horizon_days: number;
  slot_interval_minutes: number;
  owner_name: string;
  avatar_url: string | null;
  service_count: number;
  min_price_cents: number | null;
  categories: string[];
  created_at: ISODate;
}

export interface ProviderProfileInput {
  business_name?: string;
  bio?: string;
  city?: string;
  service_areas?: string[];
  years_experience?: number;
  timezone?: string;
  min_notice_minutes?: number;
  booking_horizon_days?: number;
  slot_interval_minutes?: number;
}

export interface WeeklyRule {
  weekday: number; // 0 = Sunday
  start: string; // "09:00"
  end: string; // "13:00"
}

export interface AvailabilityException {
  id: UUID;
  date: string; // YYYY-MM-DD
  kind: "unavailable" | "custom_hours";
  start: string | null;
  end: string | null;
  reason: string;
}

export interface ProviderAvailability {
  rules: WeeklyRule[];
  exceptions?: AvailabilityException[];
}

export interface VerificationDocument {
  id: UUID;
  provider_id: UUID;
  document_type: string;
  file_name: string;
  content_type: string;
  size_bytes: number;
  status: string;
  review_note: string | null;
  reviewed_at: ISODate | null;
  created_at: ISODate;
}

export interface PendingProvider extends ProviderProfile {
  documents: VerificationDocument[];
}

// ───────────────────────── Booking ─────────────────────────

export type BookingStatus =
  | "pending"
  | "accepted"
  | "rejected"
  | "confirmed"
  | "in_progress"
  | "completed"
  | "cancelled"
  | "disputed"
  | "expired";

export interface Booking {
  id: UUID;
  reference: string;
  customer_id: UUID;
  customer_name: string;
  customer_phone?: string | null;
  provider_id: UUID;
  provider_name: string;
  service_id: UUID;
  service_title: string;
  category_name: string;
  starts_at: ISODate;
  ends_at: ISODate;
  timezone: string;
  status: BookingStatus;
  price_cents: number;
  platform_fee_cents: number;
  currency: string;
  customer_notes: string;
  address?: string;
  source: string;
  cancellation_reason?: string | null;
  payment_status: string | null;
  has_review: boolean;
  /** Statuses this user may move the booking to. Drives every action button. */
  allowed_actions: BookingStatus[];
  accepted_at?: ISODate | null;
  confirmed_at?: ISODate | null;
  completed_at?: ISODate | null;
  cancelled_at?: ISODate | null;
  created_at: ISODate;
}

export interface BookingHistoryEntry {
  from_status: BookingStatus | null;
  to_status: BookingStatus;
  actor_role: Role | "system";
  reason: string;
  created_at: ISODate;
}

export interface Slot {
  start: ISODate;
  end: ISODate;
}

export interface DaySlots {
  date: string;
  timezone: string;
  slots: Slot[];
}

// ───────────────────────── Payments ─────────────────────────

export interface Payment {
  id: UUID;
  booking_id: UUID;
  booking_reference: string;
  service_title: string;
  customer_id: UUID;
  customer_name: string;
  provider_name: string;
  amount_cents: number;
  currency: string;
  status: "pending" | "processing" | "succeeded" | "failed" | "refunded" | "partially_refunded" | string;
  gateway: string;
  checkout_url?: string;
  refunded_cents: number;
  failure_reason?: string | null;
  paid_at: ISODate | null;
  created_at: ISODate;
}

export interface Refund {
  id: UUID;
  payment_id: UUID;
  booking_id: UUID;
  booking_reference: string;
  customer_name: string;
  amount_cents: number;
  status: string;
  reason: string;
  policy: string;
  decision_note: string | null;
  decided_at: ISODate | null;
  failure_reason: string | null;
  created_at: ISODate;
}

export interface Invoice {
  number: string;
  booking_id: UUID;
  issued_at: ISODate;
  customer_name: string;
  customer_email: string;
  provider_name: string;
  service_title: string;
  scheduled_for: ISODate;
  currency: string;
  subtotal_cents: number;
  platform_fee_cents: number;
  paid_cents: number;
  refunded_cents: number;
  payment_status: string;
  paid_at: ISODate | null;
  payment_gateway: string;
}

export interface SandboxSession {
  id: string;
  amount_cents: number;
  currency: string;
  description: string;
  status: string;
  payment_id: string;
  created_at: ISODate;
}

export interface Earnings {
  currency: string;
  gross_cents: number;
  platform_fees_cents: number;
  refunded_cents: number;
  net_cents: number;
  pending_cents: number;
  transactions: Payment[];
}

// ───────────────────────── Notifications ─────────────────────────

export interface AppNotification {
  id: UUID;
  type: string;
  title: string;
  body: string;
  data: { link?: string; booking_id?: string; [key: string]: unknown } | null;
  read_at: ISODate | null;
  created_at: ISODate;
}

// ═════════════════════ Section 2 (contract, in progress) ═════════════════════

export interface SearchUnderstood {
  category?: string;
  city?: string;
  min_price_cents?: number;
  max_price_cents?: number;
  min_rating?: number;
  location_type?: string;
  terms?: string[];
  area?: string;
  concepts?: string[];
  language?: "en" | "bn" | string;
  [key: string]: unknown;
}

export interface SearchMeta extends Meta {
  mode?: "hybrid" | "keyword" | "semantic";
  engine?: Engine;
  understood?: SearchUnderstood | null;
  /** Filters the server relaxed to find results (live server sends a list). */
  relaxed?: string[] | boolean | null;
  notice?: string | null;
}

export interface SearchSuggest {
  services: { id: UUID; slug: string; title: string }[];
  categories: { slug: string; name: string }[];
  providers: { slug: string; business_name: string }[];
}

export interface SearchHistoryItem {
  query: string;
  created_at: ISODate;
}

export interface Recommendation {
  service: Listing;
  score: number;
  strategy: "content" | "collaborative" | "popularity" | "hybrid" | string;
  reasons: string[];
}

// Reviews
export interface ReviewAspect {
  aspect: string;
  sentiment: "positive" | "neutral" | "negative" | string;
  score: number;
  evidence?: string;
}

export interface ReviewAnalysis {
  sentiment: "positive" | "neutral" | "negative" | string;
  score: number;
  aspects: ReviewAspect[];
  topics: string[];
  is_complaint: boolean;
  engine: Engine;
  summary?: string;
  model?: string;
}

export interface Review {
  id: UUID;
  booking_id: UUID;
  service_id: UUID;
  service_title: string;
  provider_id: UUID;
  provider_name: string;
  customer_name: string;
  rating: number;
  comment: string;
  status: "published" | "hidden" | "flagged" | string;
  provider_response: string | null;
  responded_at: ISODate | null;
  created_at: ISODate;
  analysis: ReviewAnalysis | null;
  reported?: boolean;
  report_count?: number;
  moderation_note?: string | null;
}

export interface ReviewInsights {
  engine: Engine;
  rating_avg: number;
  rating_count: number;
  distribution: Record<string, number>;
  sentiment: { positive: number; neutral: number; negative: number };
  aspects: { aspect: string; score: number; mentions: number; label: "strength" | "weakness" | "neutral" | string }[];
  top_complaints: { topic: string; count: number }[];
  top_praise: { topic: string; count: number }[];
  summary: string;
  trend: { month: string; avg_rating: number; net_sentiment: number; count: number }[];
  generated_at: ISODate;
}

// Support
export type TicketStatus = "open" | "pending" | "resolved" | "closed";
export type Urgency = "low" | "medium" | "high" | "critical";

export interface TicketMessage {
  id: UUID;
  author_role: Role | "system" | string;
  author_name: string;
  body: string;
  is_internal: boolean;
  created_at: ISODate;
}

export interface Ticket {
  id: UUID;
  reference: string;
  subject: string;
  status: TicketStatus;
  category: string;
  urgency: Urgency;
  department: string;
  booking_id: UUID | null;
  requester_name: string;
  assignee_id: UUID | null;
  ai_summary: string | null;
  ai_engine: Engine | null;
  duplicate_of: UUID | null;
  last_message_at: ISODate | null;
  created_at: ISODate;
  messages?: TicketMessage[];
  /** Admin only. Live server sends {summary, engine, signals, duplicates}; a reply draft comes from POST …/suggest-reply. */
  ai?: {
    summary: string;
    suggested_reply?: string;
    signals?: string[] | null;
    duplicates: { id: UUID; reference: string; subject: string; similarity: number }[] | null;
    engine: Engine;
  };
}

// Disputes
export type DisputeReason = "no_show" | "poor_quality" | "incomplete_work" | "overcharged" | "damage" | "other";
export type DisputeStatus = "open" | "under_review" | "resolved_refund" | "resolved_no_refund";

export interface Dispute {
  id: UUID;
  booking_id: UUID;
  booking_reference: string;
  service_title: string;
  customer_name: string;
  provider_name: string;
  amount_paid_cents: number;
  reason: DisputeReason;
  details: string;
  status: DisputeStatus;
  resolution_note: string | null;
  refund_id: UUID | null;
  created_at: ISODate;
  decided_at: ISODate | null;
  provider_response?: string | null;
  ai_brief?: {
    summary?: string;
    evidence?: string[];
    engine?: Engine;
    [key: string]: unknown;
  } | string | null;
}

// Dashboards & analytics
export interface CustomerDashboard {
  counts: { upcoming: number; completed: number; cancelled: number; total: number };
  upcoming: Booking[];
  spend_cents_total: number;
  spend_by_month: { month: string; cents: number }[];
  top_categories: { name: string; count: number }[];
  pending_reviews: Booking[];
}

/**
 * GET /provider/dashboard (live shape). Money is the provider's net (price minus
 * platform fee) from completed jobs; rates and top_services cover 90 days;
 * peak_hours weekday 0 = Sunday, hour in the provider's timezone.
 */
export interface ProviderDashboard {
  kpis: {
    revenue_cents_30d: number;
    /** Percent (54.17 = +54%); null when the previous 30 days had no earnings. */
    revenue_change_pct: number | null;
    bookings_30d: number;
    pending_requests: number;
    completion_rate: number;
    cancellation_rate: number;
    rating_avg: number;
    repeat_customer_rate: number;
  };
  revenue_series: { date: string; cents: number }[];
  upcoming: Booking[];
  pending_requests?: Booking[] | null;
  top_services: { service_id: UUID; title: string; bookings: number; revenue_cents: number }[];
  peak_hours: { weekday: number; hour: number; count: number }[];
}

export interface HistoryPoint {
  week_start: string;
  bookings: number;
  revenue_cents: number;
}

export interface ForecastPoint {
  week_start: string;
  bookings: number;
  lower: number;
  upper: number;
  revenue_cents: number;
}

export interface Forecast {
  method: string;
  kind: "predicted";
  horizon_weeks: number;
  points: ForecastPoint[];
  /** Contract named MAPE; the live backend reports WAPE with this richer shape. Both are optional. */
  backtest?: {
    mape?: number;
    baseline_mape?: number;
    metric?: string;
    holdout_weeks?: number;
    error?: number;
    baseline_error?: number;
    beats_baseline?: boolean;
    baseline: string;
  } | null;
  note?: string;
}

export interface ProviderAnalytics {
  history: HistoryPoint[];
  forecast: Forecast;
  cancellation_risk: { booking_id: UUID; reference: string; starts_at: ISODate; status?: string; probability: number; factors: string[] | null }[];
  churn_risk: { customer_name: string; last_booking_at: ISODate; bookings: number; probability: number; reason: string }[];
  /** Over the requested `weeks`: completed jobs, net earnings, cancel rate; rating is the service's overall average. */
  service_performance: {
    service_id: UUID;
    title: string;
    bookings: number;
    revenue_cents: number;
    cancellation_rate: number;
    rating_avg: number;
  }[];
  /** Always present. When no model is trained yet: version 0, zero trained_at, method "heuristic (…)". */
  model: ProviderRiskModel | null;
}

export interface ProviderRiskModel {
  name: string;
  method?: string;
  version: number;
  auc?: number | null;
  baseline_auc?: number | null;
  samples: number;
  positive_rate?: number | null;
  trained_at?: ISODate | null;
  features?: string[] | null;
}

export interface Insight {
  kind: "opportunity" | "risk" | "info";
  title: string;
  detail: string;
  metric: string;
  value: number | string;
  evidence: string[];
}

export interface ProviderInsights {
  engine: Engine;
  generated_at: ISODate;
  insights: Insight[];
}

export interface InsightAnswer {
  engine: Engine;
  answer: string;
  facts: { label: string; value: string | number }[];
  tools_used: string[];
}

export interface AdminDashboard {
  kpis: {
    gmv_cents_30d: number;
    platform_fee_cents_30d: number;
    bookings_30d: number;
    active_customers_30d: number;
    active_providers: number;
    pending_verifications: number;
    open_disputes: number;
    open_tickets: number;
    open_fraud_flags: number;
    pending_refunds: number;
  };
  gmv_series: { date: string; cents: number }[];
  bookings_by_status: { status: string; count: number }[];
  top_categories: { name: string; bookings: number; gmv_cents: number }[];
  signups_series: { date: string; customers: number; providers: number }[];
}

export interface AdminForecast {
  history: HistoryPoint[];
  forecast: Forecast;
  by_category: { category: string; next_week_bookings: number; lower: number; upper: number }[];
}

// Fraud
export interface FraudFlag {
  id: UUID;
  subject_type: "user" | "provider" | "review" | "payment";
  subject_id: UUID;
  subject_label: string;
  rule: string;
  severity: "low" | "medium" | "high";
  score: number;
  details: { explanation: string; evidence: unknown[] };
  status: "open" | "dismissed" | "confirmed";
  review_note: string | null;
  reviewed_at: ISODate | null;
  created_at: ISODate;
}

// Assistant
export interface Conversation {
  id: UUID;
  title: string;
  language?: "en" | "bn" | string;
  created_at: ISODate;
  updated_at?: ISODate;
  /** Omitted until the first message is sent. */
  last_message_at?: ISODate | null;
}

export type AssistantCardType = "services" | "providers" | "slots" | "booking" | "bookings" | "comparison" | "citations";

export interface AssistantCard {
  type: AssistantCardType;
  data: unknown;
}

/** pending until the customer presses Confirm/Cancel; the server never executes on its own. */
export type AssistantActionStatus = "pending" | "confirmed" | "cancelled" | "expired" | "failed";

export interface AssistantAction {
  id: UUID;
  kind: "create_booking" | "cancel_booking" | string;
  summary: string;
  params: Record<string, unknown>;
  status?: AssistantActionStatus | string;
  expires_at: ISODate;
}

export interface AssistantMessage {
  id: UUID;
  role: "user" | "assistant";
  content: string;
  cards: AssistantCard[] | null;
  actions?: AssistantAction[] | null;
  engine?: Engine;
  created_at: ISODate;
}

export interface ConversationDetail extends Conversation {
  messages: AssistantMessage[];
}

// Knowledge (RAG)
export interface Citation {
  n: number;
  document_id: UUID;
  title: string;
  source: string;
  snippet: string;
  score: number;
  heading?: string;
}

export interface KnowledgeAnswer {
  engine: Engine;
  answer: string;
  found: boolean;
  citations: Citation[];
  question?: string;
  language?: "en" | "bn" | string;
}

export interface KnowledgeDocument {
  id: UUID;
  title: string;
  source: string;
  content?: string;
  visibility: "public" | "customer" | "provider" | "admin";
  chunk_count?: number;
  /** Live server: pending | indexed | failed, plus `builtin` for repository-synced, read-only documents. */
  status?: "pending" | "indexed" | "failed" | string;
  builtin?: boolean;
  error?: string | null;
  indexed_at?: ISODate | null;
  created_at?: ISODate;
  updated_at?: ISODate;
}

// AI description generator
export interface ServiceDescriptionDraft {
  engine: Engine;
  description: string;
  seo_title: string;
  seo_description: string;
  tags: string[];
  warnings: string[];
}

// Admin AI & ops
export interface EvalSuite {
  name: string;
  cases: number;
  passed: number;
  metric: string;
  value: number;
  /** Live server extras: per-suite engine, skipped cases, pass threshold and verdict, failing cases. */
  engine?: Engine;
  skipped?: number;
  threshold?: number;
  pass?: boolean;
  failures?: unknown[] | null;
}

export interface EvalReport {
  id: UUID;
  ran_at: ISODate;
  engine: Engine;
  suites: EvalSuite[] | null;
  passed?: boolean;
  duration?: string;
}

export interface AdminAIOverview {
  /** embeddings is e.g. "local:hash-concepts-v1" on the live server; model is "" when no LLM key is set. */
  providers: { chat: "gemini" | "openai" | "none" | string; embeddings: "gemini" | "openai" | "local" | string; model?: string; pgvector?: boolean };
  usage_today: { requests: number; tokens: number; cost_usd: number };
  usage_series: { date: string; requests: number; tokens: number; cost_usd: number; fallbacks: number }[] | null;
  by_feature: { feature: string; requests: number; llm: number; baseline: number; errors: number }[] | null;
  review_sentiment: { positive: number; neutral: number; negative: number };
  top_aspects: { aspect: string; score: number; mentions?: number }[] | null;
  open_fraud_flags: number;
  churn_at_risk: number;
  tool_calls_7d?: Record<string, number> | null;
  features?: Record<string, boolean>;
  latest_eval: EvalReport | null;
}

export interface AdminAISettings {
  features: Record<string, boolean>;
  daily_user_requests: number;
  daily_user_tokens: number;
  monthly_budget_usd: number;
  daily_budget_usd?: number;
  available_features?: string[];
  provider?: string;
  model?: string;
}

export interface AuditLog {
  /** bigint on the server. */
  id: number | string;
  actor_id: UUID | null;
  actor_name?: string;
  actor_role?: string;
  action: string;
  entity_type: string;
  entity_id: string;
  metadata?: Record<string, unknown>;
  ip?: string;
  request_id?: string;
  created_at: ISODate;
}

export interface Job {
  /** bigint on the server. */
  id: number | string;
  kind: string;
  /** DB values: queued | running | done | dead. The list filter also accepts `failed` (queued after an error). */
  status: "queued" | "running" | "done" | "dead" | string;
  attempts: number;
  max_attempts: number;
  last_error: string | null;
  run_at?: ISODate;
  created_at: ISODate;
  completed_at?: ISODate | null;
}

export interface SystemStatus {
  database: Record<string, unknown>;
  queue: { queued: number; running: number; dead: number; failing: number };
  ai?: { provider: string; model: string; embeddings: string; pgvector: boolean };
  outbox_lag_seconds: number;
  redis: string | boolean | Record<string, unknown>;
  version: string;
  uptime_seconds: number;
}

export interface Announcement {
  id: UUID;
  title: string;
  body: string;
  audience?: "all" | Role | string;
  level?: "info" | "warning" | "critical" | string;
  starts_at?: ISODate | null;
  ends_at?: ISODate | null;
  is_active?: boolean;
  created_at?: ISODate;
}
