"use client";

import { zodResolver } from "@hookform/resolvers/zod";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { AnimatePresence, motion, useReducedMotion } from "motion/react";
import { ArrowLeft, ArrowRight, CalendarCheck, CircleCheckBig, Clock, CreditCard, MapPin, ShieldCheck, UserRound } from "lucide-react";
import Link from "next/link";
import { useEffect, useRef, useState } from "react";
import { useForm, useWatch } from "react-hook-form";
import { z } from "@/lib/zod";
import { api, isApiError, newIdempotencyKey } from "@/lib/api/client";
import { applyApiErrors, errorMessage } from "@/lib/api/forms";
import type { Booking, Listing, Slot, UserProfile } from "@/lib/api/types";
import { homeFor } from "@/lib/auth/access";
import { useSession } from "@/lib/auth/session";
import { formatDate, formatDuration, formatMoney, formatPrice, formatTimeRange, LOCATION_LABELS, tzLabel } from "@/lib/format";
import { cn } from "@/lib/cn";
import { StatusBadge } from "@/components/booking/Status";
import { SlotPicker } from "@/components/booking/SlotPicker";
import { ServiceCover } from "@/components/catalog/Cards";
import { Button, ButtonLink } from "@/components/ui/Button";
import { Field, FormError, Input, Textarea } from "@/components/ui/Field";
import { OrbitLoader } from "@/components/ui/OrbitLoader";

const STEPS = ["When", "Where & notes", "Review"] as const;

function detailsSchema(addressRequired: boolean) {
  return z.object({
    address: addressRequired
      ? z.string().trim().min(5, "Please enter the address where the job happens.").max(300, "Keep the address under 300 characters.")
      : z.string().trim().max(300, "Keep the address under 300 characters."),
    customer_notes: z.string().trim().max(1000, "Notes can be at most 1000 characters."),
  });
}
type Details = z.infer<ReturnType<typeof detailsSchema>>;

/**
 * Booking flow: real slots → address/notes → review → POST /bookings with an
 * Idempotency-Key. The key is tied to the exact request body: retrying the same
 * submission (network error / 5xx) reuses it; any change, or a 4xx answer
 * (which the API stores and would replay), gets a fresh key.
 */
export function BookingFlow({ listing, horizonDays, initialDate }: { listing: Listing; horizonDays?: number; initialDate?: string }) {
  const { user, status } = useSession();
  const reduce = useReducedMotion();
  const qc = useQueryClient();
  const tz = listing.provider_timezone || "Asia/Dhaka";
  const addressRequired = listing.location_type === "on_site";

  const [step, setStep] = useState(0);
  const [dir, setDir] = useState(1);
  const [slot, setSlot] = useState<Slot | null>(null);
  const [slotNote, setSlotNote] = useState<string | null>(null);
  const [submitError, setSubmitError] = useState<string | null>(null);
  const [created, setCreated] = useState<Booking | null>(null);
  const keyRef = useRef<{ sig: string; key: string } | null>(null);

  const form = useForm<Details>({
    resolver: zodResolver(detailsSchema(addressRequired)),
    defaultValues: { address: "", customer_notes: "" },
    mode: "onTouched",
  });
  const details = useWatch({ control: form.control });

  const profile = useQuery({
    queryKey: ["me", "profile"],
    queryFn: async () => (await api.get<UserProfile>("/me/profile")).data,
    enabled: user?.role === "customer",
  });

  // Prefill the address once from the profile (only if the field is still empty).
  const prefilled = useRef(false);
  useEffect(() => {
    if (prefilled.current || !profile.data) return;
    prefilled.current = true;
    if (!form.getValues("address") && profile.data.address) form.setValue("address", profile.data.address);
  }, [profile.data, form]);

  const go = (next: number) => {
    setDir(next > step ? 1 : -1);
    setStep(next);
  };

  const create = useMutation({
    mutationFn: async (body: { service_id: string; starts_at: string; address: string; customer_notes: string }) => {
      const sig = JSON.stringify(body);
      if (!keyRef.current || keyRef.current.sig !== sig) keyRef.current = { sig, key: newIdempotencyKey() };
      return (await api.post<Booking>("/bookings", body, { idempotencyKey: keyRef.current.key })).data;
    },
    onSuccess: (b) => {
      keyRef.current = null;
      setCreated(b);
      qc.invalidateQueries({ queryKey: ["bookings"] });
      qc.invalidateQueries({ queryKey: ["dashboard"] });
      qc.invalidateQueries({ queryKey: ["slots", listing.id] });
      qc.invalidateQueries({ queryKey: ["next-available", listing.id] });
    },
    onError: (e) => {
      // A 4xx answer is stored server-side for this key; a new attempt needs a new key.
      if (isApiError(e) && e.status >= 400 && e.status < 500) keyRef.current = null;
      if (isApiError(e) && e.code === "slot_unavailable") {
        setSlot(null);
        setSlotNote("That time was just taken by someone else. Pick another slot — the list below is fresh.");
        qc.invalidateQueries({ queryKey: ["slots", listing.id] });
        qc.invalidateQueries({ queryKey: ["next-available", listing.id] });
        go(0);
        return;
      }
      if (isApiError(e) && e.status === 403) {
        setSubmitError("Only customer accounts can book services. Sign in with a customer account to continue.");
        return;
      }
      if (isApiError(e) && e.fields) {
        if (e.fields.starts_at) {
          setSlot(null);
          setSlotNote(`Time: ${e.fields.starts_at}`);
          go(0);
          return;
        }
        const msg = applyApiErrors(e, form.setError, ["address", "customer_notes"]);
        if (e.fields.address || e.fields.customer_notes) go(1);
        setSubmitError(msg);
        return;
      }
      setSubmitError(errorMessage(e));
    },
  });

  // ── gates ──
  if (status === "loading") {
    return (
      <div className="flex min-h-[40vh] items-center justify-center gap-3 text-sm text-muted">
        <OrbitLoader size={22} label="Checking your session" /> Checking your session…
      </div>
    );
  }
  if (!user) {
    const next = `/services/${listing.slug}/book`;
    return (
      <GateCard title="Sign in to book" body="Booking needs a customer account so the provider can confirm with you and you can pay securely after they accept.">
        <ButtonLink href={`/login?next=${encodeURIComponent(next)}`}>Sign in</ButtonLink>
        <ButtonLink href={`/register?next=${encodeURIComponent(next)}`} variant="outline">
          Create a customer account
        </ButtonLink>
      </GateCard>
    );
  }
  if (user.role !== "customer") {
    return (
      <GateCard title="Bookings are made from customer accounts" body={`You’re signed in as a ${user.role}. Providers and admins can’t book services from this account.`}>
        <ButtonLink href={homeFor(user.role)}>Back to my {user.role === "provider" ? "workspace" : "console"}</ButtonLink>
      </GateCard>
    );
  }

  if (created) return <BookingCreated booking={created} listing={listing} />;

  const variants = {
    enter: (d: number) => (reduce ? { opacity: 0 } : { opacity: 0, x: 28 * d }),
    center: { opacity: 1, x: 0 },
    exit: (d: number) => (reduce ? { opacity: 0 } : { opacity: 0, x: -28 * d }),
  };

  return (
    <div className="grid gap-8 lg:grid-cols-[minmax(0,1.6fr)_minmax(280px,1fr)]">
      <div className="min-w-0">
        {/* Step indicator */}
        <ol className="mb-8 grid grid-cols-3 gap-2" aria-label="Booking steps">
          {STEPS.map((label, i) => {
            const done = i < step;
            const current = i === step;
            return (
              <li key={label} aria-current={current ? "step" : undefined}>
                <div className="relative h-[3px] overflow-hidden rounded-full bg-line">
                  {(done || current) && (
                    <motion.span
                      className={cn("absolute inset-y-0 left-0 rounded-full", done ? "bg-jade" : "bg-tangerine")}
                      initial={reduce ? false : { width: 0 }}
                      animate={{ width: "100%" }}
                      transition={{ duration: 0.4, ease: [0.22, 1, 0.36, 1] }}
                    />
                  )}
                </div>
                <p className={cn("mt-2 font-mono text-[11px] uppercase tracking-wider", current ? "text-ink" : "text-muted")}>
                  {String(i + 1).padStart(2, "0")} — {label}
                </p>
              </li>
            );
          })}
        </ol>

        <AnimatePresence mode="wait" custom={dir} initial={false}>
          <motion.section
            key={step}
            custom={dir}
            variants={variants}
            initial="enter"
            animate="center"
            exit="exit"
            transition={{ duration: 0.22, ease: [0.22, 1, 0.36, 1] }}
            aria-labelledby={`step-${step}-title`}
          >
            {step === 0 && (
              <div>
                <h2 id="step-0-title" className="font-display text-3xl">
                  Pick a day and time
                </h2>
                <p className="mt-1 text-sm text-muted">Only genuinely free slots are shown — computed from {listing.provider_name}’s working hours, days off and existing bookings.</p>
                {slotNote && (
                  <p role="alert" className="mt-4 rounded-xl border border-ochre/40 bg-ochre-soft/60 px-4 py-3 text-sm">
                    {slotNote}
                  </p>
                )}
                <div className="mt-6">
                  <SlotPicker
                    serviceId={listing.id}
                    timezone={tz}
                    horizonDays={horizonDays}
                    initialDate={initialDate}
                    value={slot}
                    onChange={(s) => {
                      setSlot(s);
                      if (s) setSlotNote(null);
                    }}
                  />
                </div>
                <div className="mt-8 flex justify-end">
                  <Button size="lg" disabled={!slot} onClick={() => go(1)} icon={<ArrowRight size={16} aria-hidden />}>
                    Continue
                  </Button>
                </div>
              </div>
            )}

            {step === 1 && (
              <form
                noValidate
                onSubmit={form.handleSubmit(() => go(2))}
                className="space-y-5"
              >
                <div>
                  <h2 id="step-1-title" className="font-display text-3xl">
                    Where, and anything they should know?
                  </h2>
                  <p className="mt-1 text-sm text-muted">{LOCATION_LABELS[listing.location_type]} — {addressRequired ? "the provider needs your address." : "an address is optional for this service."}</p>
                </div>
                <Field label="Address" required={addressRequired} error={form.formState.errors.address?.message} hint={addressRequired ? "House, road, area and city." : "Optional."}>
                  {(p) => <Input {...p} {...form.register("address")} autoComplete="street-address" placeholder="House 12, Road 5, Dhanmondi, Dhaka" />}
                </Field>
                <Field
                  label="Notes for the provider"
                  error={form.formState.errors.customer_notes?.message}
                  hint={`${details.customer_notes?.length ?? 0}/1000 — describe the problem, access instructions, model numbers…`}
                >
                  {(p) => <Textarea {...p} {...form.register("customer_notes")} rows={5} maxLength={1000} placeholder="e.g. Laptop shuts down after 10 minutes of gaming; fan is very loud." />}
                </Field>
                <div className="flex justify-between gap-3 pt-2">
                  <Button variant="ghost" onClick={() => go(0)} icon={<ArrowLeft size={16} aria-hidden />}>
                    Back
                  </Button>
                  <Button type="submit" size="lg" icon={<ArrowRight size={16} aria-hidden />}>
                    Review booking
                  </Button>
                </div>
              </form>
            )}

            {step === 2 && slot && (
              <div className="space-y-6">
                <div>
                  <h2 id="step-2-title" className="font-display text-3xl">
                    Review and request
                  </h2>
                  <p className="mt-1 text-sm text-muted">Nothing is charged now.</p>
                </div>
                <dl className="divide-y divide-line rounded-[var(--radius-card)] border border-line bg-paper-3">
                  <ReviewRow icon={<CalendarCheck size={16} />} label="When" onEdit={() => go(0)}>
                    <span className="block font-medium">{formatDate(slot.start, tz)}</span>
                    <span className="block font-mono text-sm">{formatTimeRange(slot.start, slot.end, tz)}</span>
                    <span className="block text-xs text-muted">{tzLabel(tz)}</span>
                  </ReviewRow>
                  <ReviewRow icon={<MapPin size={16} />} label="Where" onEdit={() => go(1)}>
                    {details.address?.trim() || <span className="text-muted">{LOCATION_LABELS[listing.location_type]}</span>}
                  </ReviewRow>
                  <ReviewRow icon={<UserRound size={16} />} label="Notes" onEdit={() => go(1)}>
                    {details.customer_notes?.trim() ? <span className="whitespace-pre-line">{details.customer_notes.trim()}</span> : <span className="text-muted">No notes</span>}
                  </ReviewRow>
                  <ReviewRow icon={<CreditCard size={16} />} label="Price">
                    <span className="font-mono text-lg">{formatPrice(listing.price_cents, listing.price_type, listing.currency)}</span>
                  </ReviewRow>
                </dl>
                <PaymentExplainer provider={listing.provider_name} />
                <FormError message={submitError} />
                <div className="flex flex-wrap justify-between gap-3">
                  <Button variant="ghost" onClick={() => go(1)} icon={<ArrowLeft size={16} aria-hidden />}>
                    Back
                  </Button>
                  <Button
                    size="lg"
                    loading={create.isPending}
                    onClick={() => {
                      setSubmitError(null);
                      const v = form.getValues();
                      create.mutate({ service_id: listing.id, starts_at: slot.start, address: v.address.trim(), customer_notes: v.customer_notes.trim() });
                    }}
                    icon={<CircleCheckBig size={17} aria-hidden />}
                  >
                    Request booking
                  </Button>
                </div>
              </div>
            )}
          </motion.section>
        </AnimatePresence>
      </div>

      <aside aria-label="Summary" className="lg:sticky lg:top-24 lg:self-start">
        <div className="overflow-hidden rounded-[var(--radius-card)] border border-line bg-paper-3">
          <div className="aspect-[16/8]">
            <ServiceCover listing={listing} />
          </div>
          <div className="p-5">
            <p className="eyebrow">{listing.category_name}</p>
            <p className="mt-1 font-display text-2xl leading-tight">{listing.title}</p>
            <p className="mt-1 text-sm text-muted">{listing.provider_name}</p>
            <dl className="mt-4 space-y-2 border-t border-line pt-4 text-sm">
              <div className="flex justify-between gap-3">
                <dt className="text-muted">Price</dt>
                <dd className="font-mono">{formatPrice(listing.price_cents, listing.price_type, listing.currency)}</dd>
              </div>
              <div className="flex justify-between gap-3">
                <dt className="text-muted">Duration</dt>
                <dd>{formatDuration(listing.duration_minutes)}</dd>
              </div>
              <div className="flex justify-between gap-3">
                <dt className="text-muted">Selected</dt>
                <dd className="text-right" aria-live="polite">
                  {slot ? (
                    <>
                      <span className="block">{formatDate(slot.start, tz)}</span>
                      <span className="block font-mono text-xs">{formatTimeRange(slot.start, slot.end, tz)}</span>
                    </>
                  ) : (
                    <span className="text-muted">No time yet</span>
                  )}
                </dd>
              </div>
            </dl>
            <p className="mt-4 flex items-start gap-2 text-xs text-muted">
              <Clock size={13} className="mt-0.5 shrink-0" aria-hidden /> All times in {tzLabel(tz)}.
            </p>
          </div>
        </div>
      </aside>
    </div>
  );
}

function ReviewRow({ icon, label, children, onEdit }: { icon: React.ReactNode; label: string; children: React.ReactNode; onEdit?: () => void }) {
  return (
    <div className="grid grid-cols-[28px_90px_1fr_auto] items-start gap-2 px-4 py-3.5 text-sm">
      <span className="mt-0.5 text-jade" aria-hidden>
        {icon}
      </span>
      <dt className="text-muted">{label}</dt>
      <dd className="min-w-0 break-words">{children}</dd>
      {onEdit ? (
        <button type="button" onClick={onEdit} className="text-xs font-medium text-jade hover:underline">
          Edit<span className="sr-only"> {label.toLowerCase()}</span>
        </button>
      ) : (
        <span />
      )}
    </div>
  );
}

function PaymentExplainer({ provider }: { provider: string }) {
  const steps = [
    { k: "Pending", d: `Your request goes to ${provider}.` },
    { k: "Accepted", d: "They accept — you’ll get a notification to pay." },
    { k: "Pay", d: "Pay securely (sandbox in this environment — no real money)." },
    { k: "Confirmed", d: "Payment received; the slot is locked in." },
  ];
  return (
    <div className="rounded-[var(--radius-card)] border border-jade/25 bg-jade-soft/40 p-4">
      <p className="flex items-center gap-2 text-sm font-medium text-jade-deep">
        <ShieldCheck size={16} aria-hidden /> You pay only after the provider accepts
      </p>
      <ol className="mt-3 grid gap-3 sm:grid-cols-4">
        {steps.map((s, i) => (
          <li key={s.k} className="text-xs">
            <p className="font-mono uppercase tracking-wider text-ink">
              {String(i + 1).padStart(2, "0")} {s.k}
            </p>
            <p className="mt-0.5 text-ink/70">{s.d}</p>
          </li>
        ))}
      </ol>
    </div>
  );
}

function GateCard({ title, body, children }: { title: string; body: string; children: React.ReactNode }) {
  return (
    <div className="mx-auto max-w-lg rounded-[var(--radius-card)] border border-line bg-paper-3 p-8 text-center">
      <h2 className="font-display text-3xl">{title}</h2>
      <p className="mt-2 text-sm text-muted">{body}</p>
      <div className="mt-6 flex flex-wrap justify-center gap-2">{children}</div>
    </div>
  );
}

function BookingCreated({ booking, listing }: { booking: Booking; listing: Listing }) {
  const reduce = useReducedMotion();
  const tz = booking.timezone || listing.provider_timezone;
  return (
    <motion.div
      initial={reduce ? false : { opacity: 0, y: 16 }}
      animate={{ opacity: 1, y: 0 }}
      transition={{ duration: 0.4, ease: [0.22, 1, 0.36, 1] }}
      className="mx-auto max-w-2xl"
      role="status"
      aria-live="polite"
    >
      <div className="rounded-[var(--radius-card)] border border-ink bg-paper-3 p-6 shadow-[var(--shadow-lift)] sm:p-8">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <StatusBadge status={booking.status} />
          <span className="font-mono text-sm tracking-wider">{booking.reference}</span>
        </div>
        <h2 className="mt-5 font-display text-4xl leading-tight">Request sent to {booking.provider_name}.</h2>
        <p className="mt-2 text-muted">
          {booking.service_title} · {formatDate(booking.starts_at, tz)} · <span className="font-mono">{formatTimeRange(booking.starts_at, booking.ends_at, tz)}</span> ({tzLabel(tz)})
        </p>
        <ol className="mt-6 space-y-3 border-t border-line pt-5">
          {[
            { k: "Pending", d: "The provider reviews your request. You’ll get a notification either way.", now: booking.status === "pending" },
            { k: "Accepted", d: "Once accepted, open the booking and pay. Your slot is held meanwhile." },
            { k: "Pay (sandbox)", d: "This environment uses a sandbox checkout — no real money moves." },
            { k: "Confirmed", d: `Payment received; ${formatMoney(booking.price_cents, booking.currency)} is held for the job.` },
          ].map((s, i) => (
            <li key={s.k} className="flex gap-3 text-sm">
              <span className={cn("mt-1 h-2.5 w-2.5 shrink-0 rounded-full", s.now ? "bg-tangerine" : "border border-line-strong")} aria-hidden />
              <span>
                <strong className="font-medium">
                  {String(i + 1).padStart(2, "0")} {s.k}
                </strong>{" "}
                <span className="text-ink/75">— {s.d}</span>
              </span>
            </li>
          ))}
        </ol>
        <div className="mt-7 flex flex-wrap gap-2">
          <ButtonLink href={`/bookings/${booking.id}`}>View booking</ButtonLink>
          <ButtonLink href="/bookings" variant="outline">
            All my bookings
          </ButtonLink>
          <Link href="/services" className="inline-flex h-10 items-center px-3 text-sm font-medium text-jade hover:underline">
            Find another service
          </Link>
        </div>
      </div>
    </motion.div>
  );
}
