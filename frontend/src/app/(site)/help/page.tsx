import type { Metadata } from "next";
import Link from "next/link";
import { HelpAssistant } from "@/components/discovery/HelpAssistant";
import { SectionLabel } from "@/components/ui/Card";

export const metadata: Metadata = {
  title: "Help & policies",
  description: "Answers about bookings, payments, cancellations, refunds, provider verification and disputes on ServiceSphere.",
};

const POLICIES = [
  {
    id: "cancellation",
    title: "Cancellations & refunds",
    body: (
      <>
        <p>Refunds follow one published, deterministic policy:</p>
        <ul className="mt-2 list-disc space-y-1 pl-5">
          <li>Nothing has been charged for pending or accepted (unpaid) bookings, so there is nothing to refund.</li>
          <li>Customer cancels a confirmed (paid) booking 24 hours or more before the start: 100% refund.</li>
          <li>Customer cancels less than 24 hours before the start: 50% refund.</li>
          <li>Provider or administrator cancels: 100% refund.</li>
        </ul>
      </>
    ),
  },
  {
    id: "payments",
    title: "When you pay",
    body: (
      <p>
        You request a time; the provider accepts or declines. Only after acceptance do you pay, and the booking becomes confirmed when the payment gateway confirms the payment. In development this is a sandbox checkout —
        no real money moves.
      </p>
    ),
  },
  {
    id: "verification",
    title: "Provider verification",
    body: <p>Providers submit identity and business documents. An administrator reviews them and approves or rejects with a note. Only approved providers appear in search and can take bookings.</p>,
  },
  {
    id: "disputes",
    title: "Disputes",
    body: (
      <p>
        If a job went wrong, open a dispute from the booking while it is in progress or within 7 days of completion. A person on our team decides the outcome — AI summaries are advisory only and never move money.
      </p>
    ),
  },
];

export default function HelpPage() {
  return (
    <div className="mx-auto max-w-[1240px] px-4 pb-24 pt-10 sm:px-6">
      <header className="grid gap-6 border-b border-line pb-8 lg:grid-cols-[1.2fr_1fr] lg:items-end">
        <div>
          <SectionLabel n="01">Help</SectionLabel>
          <h1 className="mt-3 font-display text-display-md">
            Ask the policies, <em className="text-jade">get the source.</em>
          </h1>
        </div>
        <p className="max-w-md text-[15px] text-muted lg:justify-self-end">
          Answers are retrieved from ServiceSphere’s published policy documents and cite them with numbered sources. If the policies don’t cover your question, the answer says so.
        </p>
      </header>

      <div className="mt-10 grid gap-12 lg:grid-cols-[minmax(0,1.5fr)_minmax(0,1fr)]">
        <section aria-label="Knowledge assistant">
          <HelpAssistant />
        </section>
        <aside aria-labelledby="policies-title">
          <SectionLabel n="02">Published policies</SectionLabel>
          <h2 id="policies-title" className="mt-2 font-display text-3xl">
            The short version
          </h2>
          <div className="mt-5 divide-y divide-line border-y border-line">
            {POLICIES.map((p) => (
              <details key={p.id} id={p.id} className="group py-4" open={p.id === "cancellation"}>
                <summary className="flex cursor-pointer list-none items-center justify-between gap-3 font-medium [&::-webkit-details-marker]:hidden">
                  {p.title}
                  <span aria-hidden className="font-mono text-muted transition-transform group-open:rotate-45">
                    +
                  </span>
                </summary>
                <div className="mt-3 text-sm leading-relaxed text-ink/80">{p.body}</div>
              </details>
            ))}
          </div>
          <p className="mt-6 text-sm text-muted">
            Still stuck?{" "}
            <Link href="/support" className="font-medium text-jade underline underline-offset-4">
              Contact support
            </Link>
            .
          </p>
        </aside>
      </div>
    </div>
  );
}
