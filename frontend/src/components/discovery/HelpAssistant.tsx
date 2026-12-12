"use client";

import { useMutation } from "@tanstack/react-query";
import { motion, useReducedMotion } from "motion/react";
import { ArrowRight, BookOpenText, CircleHelp } from "lucide-react";
import Link from "next/link";
import { Fragment, useId, useState, type ReactNode } from "react";
import { api, isNotImplemented } from "@/lib/api/client";
import { errorMessage } from "@/lib/api/forms";
import type { Citation, KnowledgeAnswer } from "@/lib/api/types";

/** Live shape adds `heading` per citation and `question`/`language` on the answer. */
type LiveCitation = Citation & { heading?: string };
type LiveAnswer = Omit<KnowledgeAnswer, "citations"> & { question?: string; language?: string; citations: LiveCitation[] };
import { cn } from "@/lib/cn";
import { EngineBadge } from "@/components/ai/AI";
import { ThinkingDots } from "@/components/ui/OrbitLoader";
import { FeatureUnavailable } from "@/components/ui/States";

const SUGGESTED = [
  "If I cancel a confirmed booking the day before, how much do I get back?",
  "When do I pay for a booking?",
  "How are providers verified?",
  "How do I open a dispute about poor work?",
];

interface Turn {
  id: number;
  question: string;
  answer?: LiveAnswer;
  error?: unknown;
}

/** Splits "text [1] more [2]" into text and citation links. */
function renderWithCitations(text: string, scope: string, known: Set<number>): ReactNode[] {
  const parts = text.split(/(\[\d+\])/g);
  return parts.map((part, i) => {
    const m = /^\[(\d+)\]$/.exec(part);
    if (m && known.has(Number(m[1]))) {
      const n = Number(m[1]);
      return (
        <sup key={i} className="mx-0.5">
          <a href={`#${scope}-cite-${n}`} className="rounded bg-jade-soft px-1 font-mono text-[10.5px] text-jade-deep no-underline hover:bg-jade hover:text-paper" aria-label={`Source ${n}`}>
            {n}
          </a>
        </sup>
      );
    }
    return <Fragment key={i}>{part}</Fragment>;
  });
}

/** Policy Q&A grounded in the knowledge base: POST /knowledge/ask → answer + numbered citations. */
export function HelpAssistant() {
  const [question, setQuestion] = useState("");
  const [turns, setTurns] = useState<Turn[]>([]);
  const [seq, setSeq] = useState(0);
  const reduce = useReducedMotion();
  const inputId = useId();

  const ask = useMutation({
    mutationFn: async (q: string) => (await api.post<LiveAnswer>("/knowledge/ask", { question: q })).data,
  });

  const submit = (q: string) => {
    const text = q.trim();
    if (text.length < 3 || ask.isPending) return;
    const id = seq + 1;
    setSeq(id);
    setTurns((t) => [{ id, question: text }, ...t]);
    setQuestion("");
    ask.mutate(text, {
      onSuccess: (answer) => setTurns((t) => t.map((x) => (x.id === id ? { ...x, answer } : x))),
      onError: (error) => setTurns((t) => t.map((x) => (x.id === id ? { ...x, error } : x))),
    });
  };

  const unavailable = turns.some((t) => t.error && isNotImplemented(t.error));

  return (
    <div>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          submit(question);
        }}
        className="rounded-[var(--radius-card)] border border-ink bg-paper-3 p-2 shadow-[var(--shadow-lift)]"
      >
        <label htmlFor={inputId} className="sr-only">
          Ask a question about ServiceSphere policies
        </label>
        <div className="flex items-end gap-2">
          <textarea
            id={inputId}
            rows={2}
            value={question}
            maxLength={500}
            onChange={(e) => setQuestion(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter" && !e.shiftKey) {
                e.preventDefault();
                submit(question);
              }
            }}
            placeholder="Ask about refunds, payments, verification, disputes… (English or বাংলা)"
            className="min-h-[56px] flex-1 resize-none bg-transparent px-3 py-2 text-[16px] placeholder:text-muted-2 focus:outline-none"
          />
          <button
            type="submit"
            disabled={question.trim().length < 3 || ask.isPending}
            className="inline-flex h-11 shrink-0 items-center gap-2 rounded-full bg-ink px-5 text-sm font-medium text-paper hover:bg-jade disabled:opacity-50"
          >
            Ask <ArrowRight size={15} aria-hidden />
          </button>
        </div>
      </form>

      <div className="mt-3 flex flex-wrap gap-2" aria-label="Suggested questions">
        {SUGGESTED.map((s) => (
          <button
            key={s}
            type="button"
            onClick={() => submit(s)}
            disabled={ask.isPending}
            className="rounded-full border border-line bg-paper-3 px-3 py-1.5 text-left text-[13px] text-ink/80 hover:border-ink hover:text-ink disabled:opacity-50"
          >
            {s}
          </button>
        ))}
      </div>

      <div className="mt-8 space-y-6" aria-live="polite" aria-busy={ask.isPending}>
        {unavailable && <FeatureUnavailable feature="The knowledge assistant" endpoint="POST /api/v1/knowledge/ask" compact />}
        {turns.map((t) => (
          <motion.article
            key={t.id}
            initial={reduce ? false : { opacity: 0, y: 10 }}
            animate={{ opacity: 1, y: 0 }}
            transition={{ duration: 0.3 }}
            className="rounded-[var(--radius-card)] border border-line bg-paper-3"
          >
            <header className="flex items-start gap-3 border-b border-line px-5 py-4">
              <CircleHelp size={18} className="mt-0.5 shrink-0 text-muted" aria-hidden />
              <p className="font-display text-xl leading-snug">{t.question}</p>
            </header>
            <div className="px-5 py-4">
              {!t.answer && !t.error && <ThinkingDots label="Searching the policies" />}
              {t.error ? (
                isNotImplemented(t.error) ? (
                  <p className="text-sm text-muted">Not available on this server yet — see the published policies below.</p>
                ) : (
                  <p className="text-sm text-brick" role="alert">
                    {errorMessage(t.error)}
                  </p>
                )
              ) : null}
              {t.answer && <AnswerBody answer={t.answer} scope={`q${t.id}`} />}
            </div>
          </motion.article>
        ))}
      </div>
    </div>
  );
}

function AnswerBody({ answer, scope }: { answer: LiveAnswer; scope: string }) {
  const known = new Set((answer.citations ?? []).map((c) => c.n));
  return (
    <div>
      <div className="mb-3 flex flex-wrap items-center gap-2">
        <EngineBadge engine={answer.engine} />
        {!answer.found && <span className="rounded-full border border-ochre/40 bg-ochre-soft px-2 py-0.5 text-[11.5px] text-ochre-ink">Not covered by our policies</span>}
      </div>
      <p lang={answer.language === "bn" ? "bn" : undefined} className={cn("whitespace-pre-line text-[15.5px] leading-relaxed text-ink/90", answer.language === "bn" && "font-bangla")}>
        {renderWithCitations(answer.answer, scope, known)}
      </p>
      {!answer.found && (
        <p className="mt-3 text-sm text-muted">
          If you need a person, open a{" "}
          <Link href="/support" className="font-medium text-jade underline underline-offset-4">
            support ticket
          </Link>
          .
        </p>
      )}
      {answer.citations?.length > 0 && (
        <div className="mt-5">
          <p className="eyebrow mb-2 flex items-center gap-1.5">
            <BookOpenText size={12} aria-hidden /> Sources
          </p>
          <ol className="grid gap-2 sm:grid-cols-2">
            {answer.citations.map((c) => (
              <li key={`${c.n}-${c.document_id}`} id={`${scope}-cite-${c.n}`} className={cn("scroll-mt-24 rounded-xl border border-line bg-paper p-3 target:border-jade target:ring-2 target:ring-jade/20")}>
                <p className="flex items-baseline gap-2 text-sm font-medium">
                  <span className="font-mono text-[11px] text-jade-deep">[{c.n}]</span>
                  {c.title}
                </p>
                {c.heading && <p className="mt-0.5 text-xs text-muted">§ {c.heading}</p>}
                <p className="mt-1 line-clamp-3 text-[13px] text-ink/75">{c.snippet}</p>
                <p className="mt-1.5 font-mono text-[10.5px] text-muted">
                  {c.source} · relevance {c.score.toFixed(2)}
                </p>
              </li>
            ))}
          </ol>
        </div>
      )}
    </div>
  );
}
