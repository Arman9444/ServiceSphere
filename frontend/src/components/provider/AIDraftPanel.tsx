"use client";

import { useMutation } from "@tanstack/react-query";
import { AnimatePresence, motion } from "motion/react";
import { AlertTriangle, Check, WandSparkles } from "lucide-react";
import { useState } from "react";
import { api, isNotImplemented } from "@/lib/api/client";
import { errorMessage } from "@/lib/api/forms";
import type { LocationType, ServiceDescriptionDraft } from "@/lib/api/types";
import { DraftNotice, EngineBadge } from "@/components/ai/AI";
import { Button } from "@/components/ui/Button";
import { Field, FormError, Input, Textarea } from "@/components/ui/Field";
import { Segmented } from "@/components/ui/Misc";
import { ThinkingDots } from "@/components/ui/OrbitLoader";
import { FeatureUnavailable } from "@/components/ui/States";
import { ChipInput } from "./shared";
import { cn } from "@/lib/cn";

export interface DraftContext {
  title: string;
  category_id: string;
  duration_minutes?: number;
  price_cents?: number;
  location_type?: LocationType;
}

export type DraftField = "description" | "seo_title" | "seo_description" | "tags";

/**
 * "Draft with AI": calls POST /provider/ai/service-description and shows an
 * editable draft. Nothing reaches the form until the provider presses "Use"
 * on a field, and nothing is saved until they save the form themselves.
 */
export function AIDraftPanel({ getContext, onUse }: { getContext: () => DraftContext; onUse: (field: DraftField, value: string | string[]) => void }) {
  const [highlights, setHighlights] = useState<string[]>([]);
  const [tone, setTone] = useState<"professional" | "friendly">("professional");
  const [language, setLanguage] = useState<"en" | "bn">("en");
  const [draft, setDraft] = useState<ServiceDescriptionDraft | null>(null);
  const [used, setUsed] = useState<Partial<Record<DraftField, boolean>>>({});
  const [localErr, setLocalErr] = useState<string | null>(null);

  const gen = useMutation({
    mutationFn: async () => {
      const ctx = getContext();
      return (
        await api.post<ServiceDescriptionDraft>("/provider/ai/service-description", {
          title: ctx.title,
          category_id: ctx.category_id,
          highlights,
          duration_minutes: ctx.duration_minutes || undefined,
          price_cents: ctx.price_cents || undefined,
          location_type: ctx.location_type,
          tone,
          language,
        })
      ).data;
    },
    onSuccess: (d) => {
      setDraft({ ...d, tags: d.tags ?? [], warnings: d.warnings ?? [], seo_title: d.seo_title ?? "", seo_description: d.seo_description ?? "", description: d.description ?? "" });
      setUsed({});
    },
  });

  const run = () => {
    const ctx = getContext();
    if (!ctx.title || ctx.title.trim().length < 3 || !ctx.category_id) {
      setLocalErr("Add a title and pick a category first — the draft is based on them.");
      return;
    }
    setLocalErr(null);
    gen.mutate();
  };

  const use = (field: DraftField) => {
    if (!draft) return;
    onUse(field, draft[field]);
    setUsed((u) => ({ ...u, [field]: true }));
  };

  const lang = language === "bn" ? "bn" : undefined;

  return (
    <section aria-labelledby="ai-draft-title" className="rounded-[var(--radius-card)] border border-line bg-paper-3">
      <header className="flex items-start justify-between gap-3 border-b border-line px-5 py-4">
        <div>
          <p className="eyebrow mb-1 inline-flex items-center gap-1.5">
            <WandSparkles size={12} className="text-tangerine-ink" aria-hidden /> Optional helper
          </p>
          <h2 id="ai-draft-title" className="font-display text-[1.45rem] leading-tight">
            Draft with AI
          </h2>
        </div>
        {draft && <EngineBadge engine={draft.engine} />}
      </header>
      <div className="space-y-4 p-5">
        <p className="text-sm text-muted">
          List what makes your service good. The helper writes a description from your facts only — it never invents certifications or guarantees.
        </p>
        <Field label="Highlights" hint="Press Enter after each one, e.g. “genuine parts”, “90-day warranty”.">
          {(p) => <ChipInput id={p.id} describedBy={p["aria-describedby"]} value={highlights} onChange={setHighlights} max={8} maxLength={80} placeholder="Add a highlight" label="Highlights" />}
        </Field>
        <div className="flex flex-wrap gap-3">
          <Segmented label="Tone" size="sm" value={tone} onChange={setTone} options={[{ value: "professional", label: "Professional" }, { value: "friendly", label: "Friendly" }]} />
          <Segmented
            label="Language"
            size="sm"
            value={language}
            onChange={setLanguage}
            options={[
              { value: "en", label: "English" },
              { value: "bn", label: <span lang="bn">বাংলা</span> },
            ]}
          />
        </div>
        <Button variant="ink" onClick={run} loading={gen.isPending} icon={<WandSparkles size={15} />} className="w-full">
          {draft ? "Generate again" : "Generate draft"}
        </Button>
        <FormError message={localErr} />

        <div aria-live="polite">
          {gen.isPending && (
            <div className="py-2">
              <ThinkingDots label="Writing a draft" />
            </div>
          )}
          {gen.isError &&
            (isNotImplemented(gen.error) ? (
              <FeatureUnavailable compact feature="The AI description helper" endpoint="POST /api/v1/provider/ai/service-description" />
            ) : (
              <FormError message={errorMessage(gen.error)} />
            ))}
        </div>

        <AnimatePresence>
          {draft && !gen.isPending && (
            <motion.div initial={{ opacity: 0, y: 8 }} animate={{ opacity: 1, y: 0 }} exit={{ opacity: 0 }} className="space-y-4 border-t border-dashed border-line-strong pt-4">
              <DraftNotice>Edit the text below, then press “Use” to copy a field into your form. Nothing is saved until you save the service.</DraftNotice>
              {draft.warnings?.length > 0 && (
                <ul className="space-y-1.5 rounded-xl border border-ochre/40 bg-ochre-soft/50 px-3.5 py-2.5 text-[13px]">
                  {draft.warnings.map((w) => (
                    <li key={w} className="flex items-start gap-2">
                      <AlertTriangle size={14} className="mt-0.5 shrink-0 text-ochre-ink" aria-hidden /> {w}
                    </li>
                  ))}
                </ul>
              )}
              <DraftField label="Description" used={used.description} onUse={() => use("description")}>
                {(p) => <Textarea {...p} lang={lang} rows={8} value={draft.description} onChange={(e) => setDraft({ ...draft, description: e.target.value })} />}
              </DraftField>
              <DraftField label="SEO title" used={used.seo_title} onUse={() => use("seo_title")} hint={`${draft.seo_title.length}/70`}>
                {(p) => <Input {...p} lang={lang} value={draft.seo_title} maxLength={70} onChange={(e) => setDraft({ ...draft, seo_title: e.target.value })} />}
              </DraftField>
              <DraftField label="SEO description" used={used.seo_description} onUse={() => use("seo_description")} hint={`${draft.seo_description.length}/170`}>
                {(p) => <Textarea {...p} lang={lang} rows={3} value={draft.seo_description} maxLength={170} onChange={(e) => setDraft({ ...draft, seo_description: e.target.value })} />}
              </DraftField>
              <DraftField label="Tags" used={used.tags} onUse={() => use("tags")}>
                {(p) => <ChipInput id={p.id} value={draft.tags} onChange={(tags) => setDraft({ ...draft, tags })} max={15} lowercase label="Draft tags" />}
              </DraftField>
            </motion.div>
          )}
        </AnimatePresence>
      </div>
    </section>
  );
}

function DraftField({
  label,
  used,
  onUse,
  hint,
  children,
}: {
  label: string;
  used?: boolean;
  onUse: () => void;
  hint?: string;
  children: (p: { id: string; "aria-invalid": boolean; "aria-describedby"?: string }) => React.ReactNode;
}) {
  return (
    <div className="space-y-1.5">
      <Field label={label} hint={hint}>
        {children}
      </Field>
      <div className="flex justify-end">
        <button
          type="button"
          onClick={onUse}
          className={cn(
            "inline-flex items-center gap-1.5 rounded-full border px-3 py-1 text-xs font-medium transition-colors",
            used ? "border-jade/30 bg-jade-soft text-jade-deep" : "border-ink/70 hover:bg-ink hover:text-paper",
          )}
        >
          {used ? <Check size={13} aria-hidden /> : null}
          {used ? `Copied to form` : `Use ${label.toLowerCase()}`}
        </button>
      </div>
    </div>
  );
}
