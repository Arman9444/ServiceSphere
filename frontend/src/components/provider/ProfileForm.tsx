"use client";

import { zodResolver } from "@hookform/resolvers/zod";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { BadgeCheck, ExternalLink, Save, Star } from "lucide-react";
import Link from "next/link";
import { useState } from "react";
import { Controller, useForm, useWatch } from "react-hook-form";
import { z } from "@/lib/zod";
import { api } from "@/lib/api/client";
import { applyApiErrors } from "@/lib/api/forms";
import type { ProviderProfile } from "@/lib/api/types";
import { formatDate, formatMoney, tzLabel } from "@/lib/format";
import { StateBadge } from "@/components/booking/Status";
import { Button } from "@/components/ui/Button";
import { PageHeader, Panel, SectionLabel } from "@/components/ui/Card";
import { Field, FormError, Input, Select, Textarea } from "@/components/ui/Field";
import { Avatar } from "@/components/ui/Misc";
import { ErrorState, Skeleton } from "@/components/ui/States";
import { useToast } from "@/components/ui/Toast";
import { ChipInput, CITIES, PROFILE_KEY, TIMEZONES, useProviderProfile } from "./shared";

const schema = z.object({
  business_name: z.string().trim().min(2, "At least 2 characters").max(120, "At most 120 characters"),
  bio: z.string().max(2000, "At most 2,000 characters"),
  city: z.string().trim().max(80),
  service_areas: z.array(z.string()).max(20, "At most 20 areas"),
  years_experience: z.string().regex(/^\d{1,2}$/, "A whole number of years (0–80)").refine((v) => Number(v) <= 80, "At most 80"),
  timezone: z.string().min(1, "Choose a timezone"),
});
type FormValues = z.infer<typeof schema>;
const KNOWN = Object.keys(schema.shape);

function ProfileEditor({ profile }: { profile: ProviderProfile }) {
  const qc = useQueryClient();
  const toast = useToast();
  const [formErr, setFormErr] = useState<string | null>(null);
  const defaults: FormValues = {
    business_name: profile.business_name,
    bio: profile.bio ?? "",
    city: profile.city ?? "",
    service_areas: profile.service_areas ?? [],
    years_experience: String(profile.years_experience ?? 0),
    timezone: profile.timezone || "Asia/Dhaka",
  };
  const {
    register,
    control,
    handleSubmit,
    setError,
    reset,
    formState: { errors, isDirty },
  } = useForm<FormValues>({ resolver: zodResolver(schema), defaultValues: defaults });

  const save = useMutation({
    mutationFn: async (v: FormValues) =>
      (
        await api.patch<ProviderProfile>("/provider/profile", {
          business_name: v.business_name.trim(),
          bio: v.bio,
          city: v.city.trim(),
          service_areas: v.service_areas,
          years_experience: Number(v.years_experience),
          timezone: v.timezone,
        })
      ).data,
    onSuccess: (p) => {
      qc.setQueryData(PROFILE_KEY, p);
      toast.success("Business profile saved");
      reset({
        business_name: p.business_name,
        bio: p.bio ?? "",
        city: p.city ?? "",
        service_areas: p.service_areas ?? [],
        years_experience: String(p.years_experience ?? 0),
        timezone: p.timezone,
      });
    },
    onError: (e) => setFormErr(applyApiErrors(e, setError, KNOWN)),
  });

  const bio = useWatch({ control, name: "bio" }) ?? "";
  const tz = useWatch({ control, name: "timezone" });
  const tzOptions = TIMEZONES.includes(profile.timezone) ? TIMEZONES : [profile.timezone, ...TIMEZONES];

  return (
    <div className="grid items-start gap-5 lg:grid-cols-[minmax(0,1fr)_320px]">
      <form
        noValidate
        onSubmit={handleSubmit((v) => {
          setFormErr(null);
          save.mutate(v);
        })}
        className="space-y-7 rounded-[var(--radius-card)] border border-line bg-paper-3 p-5 sm:p-6"
      >
        <fieldset className="space-y-4">
          <legend className="mb-1">
            <SectionLabel n={1}>Business</SectionLabel>
          </legend>
          <Field label="Business name" required error={errors.business_name?.message}>
            {(p) => <Input {...p} {...register("business_name")} maxLength={120} />}
          </Field>
          <Field label="About your business" error={errors.bio?.message} hint={`${bio.length}/2,000 · Experience, specialities, what customers can expect.`}>
            {(p) => <Textarea {...p} {...register("bio")} rows={6} />}
          </Field>
          <Field label="Years of experience" error={errors.years_experience?.message}>
            {(p) => <Input {...p} {...register("years_experience")} inputMode="numeric" className="max-w-[8rem]" />}
          </Field>
        </fieldset>

        <fieldset className="space-y-4">
          <legend className="mb-1">
            <SectionLabel n={2}>Where you work</SectionLabel>
          </legend>
          <Field label="City" error={errors.city?.message}>
            {(p) => (
              <>
                <Input {...p} {...register("city")} list="ss-profile-cities" maxLength={80} />
                <datalist id="ss-profile-cities">
                  {CITIES.map((c) => (
                    <option key={c} value={c} />
                  ))}
                </datalist>
              </>
            )}
          </Field>
          <Field label="Service areas" error={errors.service_areas?.message} hint="Neighbourhoods you cover (up to 20). Press Enter after each.">
            {(p) => (
              <Controller
                control={control}
                name="service_areas"
                render={({ field }) => (
                  <ChipInput id={p.id} describedBy={p["aria-describedby"]} invalid={p["aria-invalid"]} value={field.value} onChange={field.onChange} max={20} maxLength={60} placeholder="e.g. Dhanmondi" label="Service areas" />
                )}
              />
            )}
          </Field>
          <Field label="Timezone" error={errors.timezone?.message} hint={`All your schedules, slots and bookings are shown in this zone — now ${tz ? tzLabel(tz) : "—"}.`}>
            {(p) => (
              <Select {...p} {...register("timezone")}>
                {tzOptions.map((t) => (
                  <option key={t} value={t}>
                    {t}
                  </option>
                ))}
              </Select>
            )}
          </Field>
        </fieldset>

        <FormError message={formErr} />
        <div className="flex flex-wrap items-center justify-end gap-2 border-t border-line pt-5">
          {isDirty && <span className="mr-auto text-xs text-tangerine-ink">Unsaved changes</span>}
          <Button variant="ghost" disabled={!isDirty} onClick={() => reset(defaults)}>
            Discard
          </Button>
          <Button type="submit" icon={<Save size={16} />} loading={save.isPending} disabled={!isDirty}>
            Save profile
          </Button>
        </div>
      </form>

      <aside className="space-y-4 lg:sticky lg:top-20">
        <Panel eyebrow="Public view" title="How customers see you">
          <div className="flex items-center gap-3">
            <Avatar name={profile.business_name} src={profile.avatar_url} size={48} />
            <div className="min-w-0">
              <p className="flex items-center gap-1.5 truncate font-display text-xl">
                {profile.business_name}
                {profile.verification_status === "approved" && <BadgeCheck size={16} className="shrink-0 text-jade" aria-label="Verified" />}
              </p>
              <p className="text-xs text-muted">Owner: {profile.owner_name}</p>
            </div>
          </div>
          <dl className="mt-4 divide-y divide-line text-sm">
            <div className="flex justify-between gap-3 py-2">
              <dt className="text-muted">Verification</dt>
              <dd>
                <StateBadge value={profile.verification_status} />
              </dd>
            </div>
            <div className="flex justify-between gap-3 py-2">
              <dt className="text-muted">Rating</dt>
              <dd className="inline-flex items-center gap-1 font-medium">
                <Star size={13} className="fill-ochre text-ochre" aria-hidden />
                {profile.rating_count ? `${profile.rating_avg.toFixed(2)} (${profile.rating_count})` : "No reviews yet"}
              </dd>
            </div>
            <div className="flex justify-between gap-3 py-2">
              <dt className="text-muted">Completed jobs</dt>
              <dd className="font-mono">{profile.completed_bookings}</dd>
            </div>
            <div className="flex justify-between gap-3 py-2">
              <dt className="text-muted">Services</dt>
              <dd className="font-mono">{profile.service_count}</dd>
            </div>
            {profile.min_price_cents !== null && (
              <div className="flex justify-between gap-3 py-2">
                <dt className="text-muted">From</dt>
                <dd className="font-mono">{formatMoney(profile.min_price_cents)}</dd>
              </div>
            )}
            <div className="flex justify-between gap-3 py-2">
              <dt className="text-muted">Member since</dt>
              <dd>{formatDate(profile.created_at, profile.timezone)}</dd>
            </div>
          </dl>
          <Link href={`/providers/${profile.slug}`} className="mt-4 inline-flex items-center gap-1 text-sm font-medium text-jade hover:underline">
            Open public profile <ExternalLink size={13} aria-hidden />
          </Link>
          <p className="mt-1 font-mono text-[11px] text-muted">/providers/{profile.slug}</p>
        </Panel>
      </aside>
    </div>
  );
}

export function ProviderProfileView() {
  const q = useProviderProfile();
  return (
    <div>
      <PageHeader eyebrow="Business profile" title="Tell customers who you are" description="Shown on your public profile and next to every service you offer." />
      {q.isPending ? (
        <Skeleton className="h-[560px]" />
      ) : q.isError ? (
        <ErrorState error={q.error} retry={() => void q.refetch()} />
      ) : (
        <ProfileEditor key={q.data.id} profile={q.data} />
      )}
    </div>
  );
}
