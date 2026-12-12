"use client";

import { zodResolver } from "@hookform/resolvers/zod";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowLeft, ExternalLink, Save } from "lucide-react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useState } from "react";
import { Controller, useForm, useWatch, type Path, type UseFormSetError } from "react-hook-form";
import { z } from "@/lib/zod";
import { api } from "@/lib/api/client";
import { applyApiErrors } from "@/lib/api/forms";
import type { Category, Listing, ListingInput, LocationType, PriceType } from "@/lib/api/types";
import { centsToTaka, formatDuration, formatMoney, LOCATION_LABELS, PRICE_TYPE_LABELS, takaToCents } from "@/lib/format";
import { StateBadge } from "@/components/booking/Status";
import { Button } from "@/components/ui/Button";
import { PageHeader, SectionLabel } from "@/components/ui/Card";
import { Field, FormError, Input, Select, Textarea } from "@/components/ui/Field";
import { useToast } from "@/components/ui/Toast";
import { AIDraftPanel, type DraftField } from "./AIDraftPanel";
import { ServiceImages } from "./ServiceImages";
import { ChipInput, CITIES } from "./shared";
import { SERVICES_KEY } from "./ServicesList";

const schema = z.object({
  category_id: z.string().min(1, "Choose a category"),
  title: z.string().trim().min(3, "Use at least 3 characters").max(140, "Keep it under 140 characters"),
  description: z.string().max(5000, "Keep it under 5,000 characters"),
  price: z
    .string()
    .trim()
    .regex(/^\d{1,7}(\.\d{1,2})?$/, "Enter an amount in taka, e.g. 1500")
    .refine((v) => takaToCents(v) <= 100_000_000, "Maximum is ৳1,000,000"),
  price_type: z.enum(["fixed", "starting_at", "hourly"]),
  duration_minutes: z.string().refine((v) => {
    const n = Number(v);
    return n >= 15 && n <= 720 && n % 15 === 0;
  }, "Between 15 minutes and 12 hours, in 15-minute steps"),
  location_type: z.enum(["on_site", "in_store", "remote"]),
  city: z.string().trim().max(80),
  tags: z.array(z.string()).max(15, "At most 15 tags"),
  status: z.enum(["draft", "active", "paused"]),
  seo_title: z.string().max(70, "At most 70 characters"),
  seo_description: z.string().max(170, "At most 170 characters"),
});

type FormValues = z.infer<typeof schema>;

const FIELD_ALIASES: Record<string, Path<FormValues>> = { price_cents: "price" };
const KNOWN = [...Object.keys(schema.shape), "price_cents"];

const DURATIONS = Array.from({ length: 48 }, (_, i) => (i + 1) * 15);

function toValues(l?: Listing): FormValues {
  return {
    category_id: l?.category_id ?? "",
    title: l?.title ?? "",
    description: l?.description ?? "",
    price: l ? String(centsToTaka(l.price_cents)) : "",
    price_type: (l?.price_type as PriceType) ?? "fixed",
    duration_minutes: String(l?.duration_minutes ?? 60),
    location_type: (l?.location_type as LocationType) ?? "on_site",
    city: l?.city ?? "Dhaka",
    tags: l?.tags ?? [],
    status: l && l.status !== "suspended" ? (l.status as FormValues["status"]) : "draft",
    seo_title: l?.seo_title ?? "",
    seo_description: l?.seo_description ?? "",
  };
}

function toInput(v: FormValues, includeStatus: boolean): ListingInput {
  return {
    category_id: v.category_id,
    title: v.title.trim(),
    description: v.description,
    price_cents: takaToCents(v.price),
    price_type: v.price_type,
    duration_minutes: Number(v.duration_minutes),
    location_type: v.location_type,
    city: v.city.trim(),
    tags: v.tags,
    ...(includeStatus ? { status: v.status } : {}),
    seo_title: v.seo_title,
    seo_description: v.seo_description,
  };
}

export function ServiceForm({ listing }: { listing?: Listing }) {
  const router = useRouter();
  const qc = useQueryClient();
  const toast = useToast();
  const [formError, setFormError] = useState<string | null>(null);
  const editing = Boolean(listing);
  const suspended = listing?.status === "suspended";

  const categories = useQuery({
    queryKey: ["categories"],
    queryFn: async () => (await api.get<Category[]>("/categories")).data ?? [],
    staleTime: 10 * 60_000,
  });

  const {
    register,
    handleSubmit,
    control,
    setError,
    setValue,
    getValues,
    reset,
    formState: { errors, isDirty },
  } = useForm<FormValues>({ resolver: zodResolver(schema), defaultValues: toValues(listing) });

  const mappedSetError: UseFormSetError<FormValues> = (name, err, opts) => setError(FIELD_ALIASES[name as string] ?? name, err, opts);

  const save = useMutation({
    mutationFn: async (v: FormValues) => {
      if (listing) return (await api.patch<Listing>(`/provider/services/${listing.id}`, toInput(v, !suspended))).data;
      return (await api.post<Listing>("/provider/services", toInput(v, true))).data;
    },
    onSuccess: (saved) => {
      qc.invalidateQueries({ queryKey: SERVICES_KEY });
      qc.setQueryData(["provider", "service", saved.id], saved);
      if (!editing) {
        toast.success("Service created", "Add photos next — services with photos get more bookings.");
        router.push(`/provider/services/${saved.id}`);
      } else {
        toast.success("Changes saved", saved.title);
        reset(toValues(saved));
      }
    },
    onError: (e) => setFormError(applyApiErrors(e, mappedSetError, KNOWN)),
  });

  const onUse = (field: DraftField, value: string | string[]) => {
    if (field === "tags") {
      const merged = Array.from(new Set([...(getValues("tags") ?? []), ...(value as string[]).map((t) => t.toLowerCase())])).slice(0, 15);
      setValue("tags", merged, { shouldDirty: true, shouldValidate: true });
    } else {
      setValue(field, value as string, { shouldDirty: true, shouldValidate: true });
    }
    toast.info("Draft copied into the form", "Review it, then save when you’re happy.");
  };

  const desc = useWatch({ control, name: "description" }) ?? "";
  const seoTitle = useWatch({ control, name: "seo_title" }) ?? "";
  const seoDesc = useWatch({ control, name: "seo_description" }) ?? "";
  const price = useWatch({ control, name: "price" });
  const priceType = useWatch({ control, name: "price_type" });

  return (
    <div>
      <Link href="/provider/services" className="mb-4 inline-flex items-center gap-1.5 text-sm text-muted hover:text-ink">
        <ArrowLeft size={15} aria-hidden /> All services
      </Link>
      <PageHeader
        eyebrow={editing ? "Edit service" : "New service"}
        title={editing ? listing!.title : "Describe what you offer"}
        description={editing ? undefined : "Be specific and honest — customers compare price, duration and what is included."}
        actions={
          editing ? (
            <div className="flex items-center gap-2">
              <StateBadge value={listing!.status} />
              {listing!.status === "active" && (
                <Link href={`/services/${listing!.slug}`} className="inline-flex items-center gap-1 text-sm font-medium text-jade hover:underline">
                  Public page <ExternalLink size={13} aria-hidden />
                </Link>
              )}
            </div>
          ) : undefined
        }
      />
      {suspended && (
        <p role="status" className="mb-5 rounded-xl border border-brick/25 bg-brick-soft/60 px-4 py-3 text-sm text-brick">
          This service was suspended by a moderator{listing?.moderation_note ? `: ${listing.moderation_note}` : "."} You can still edit it; contact support to have it reviewed again.
        </p>
      )}

      <div className="grid items-start gap-6 lg:grid-cols-[minmax(0,1fr)_360px]">
        <div className="space-y-6">
          <form
            noValidate
            onSubmit={handleSubmit((v) => {
              setFormError(null);
              save.mutate(v);
            })}
            className="space-y-8 rounded-[var(--radius-card)] border border-line bg-paper-3 p-5 sm:p-6"
          >
            <fieldset className="space-y-4">
              <legend className="mb-1">
                <SectionLabel n={1}>Basics</SectionLabel>
              </legend>
              <Field label="Category" required error={errors.category_id?.message}>
                {(p) => (
                  <Select {...p} {...register("category_id")} disabled={categories.isPending}>
                    <option value="">{categories.isPending ? "Loading categories…" : "Choose a category"}</option>
                    {categories.data?.map((c) => (
                      <option key={c.id} value={c.id}>
                        {c.name}
                        {c.name_bn ? ` · ${c.name_bn}` : ""}
                      </option>
                    ))}
                  </Select>
                )}
              </Field>
              <Field label="Title" required error={errors.title?.message} hint="What the customer gets, e.g. “Split AC deep service (1–2 ton)”.">
                {(p) => <Input {...p} {...register("title")} maxLength={140} autoComplete="off" />}
              </Field>
              <Field label="Description" error={errors.description?.message} hint={`${desc.length.toLocaleString()}/5,000 · What’s included, what isn’t, what the customer should prepare.`}>
                {(p) => <Textarea {...p} {...register("description")} rows={8} />}
              </Field>
            </fieldset>

            <fieldset className="space-y-4">
              <legend className="mb-1">
                <SectionLabel n={2}>Price & time</SectionLabel>
              </legend>
              <div className="grid gap-4 sm:grid-cols-3">
                <Field label="Price (৳)" required error={errors.price?.message} hint={price && !errors.price ? `Shown as ${priceType === "starting_at" ? "from " : ""}${formatMoney(takaToCents(price))}${priceType === "hourly" ? " / hr" : ""}` : "In taka"}>
                  {(p) => <Input {...p} {...register("price")} inputMode="decimal" placeholder="1500" />}
                </Field>
                <Field label="Price type" error={errors.price_type?.message}>
                  {(p) => (
                    <Select {...p} {...register("price_type")}>
                      {Object.entries(PRICE_TYPE_LABELS).map(([v, l]) => (
                        <option key={v} value={v}>
                          {l}
                        </option>
                      ))}
                    </Select>
                  )}
                </Field>
                <Field label="Duration" required error={errors.duration_minutes?.message} hint="Blocks this much of your calendar.">
                  {(p) => (
                    <Select {...p} {...register("duration_minutes")}>
                      {DURATIONS.map((d) => (
                        <option key={d} value={String(d)}>
                          {formatDuration(d)}
                        </option>
                      ))}
                    </Select>
                  )}
                </Field>
              </div>
            </fieldset>

            <fieldset className="space-y-4">
              <legend className="mb-1">
                <SectionLabel n={3}>Where</SectionLabel>
              </legend>
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label="Location" error={errors.location_type?.message}>
                  {(p) => (
                    <Select {...p} {...register("location_type")}>
                      {Object.entries(LOCATION_LABELS).map(([v, l]) => (
                        <option key={v} value={v}>
                          {l}
                        </option>
                      ))}
                    </Select>
                  )}
                </Field>
                <Field label="City" error={errors.city?.message}>
                  {(p) => (
                    <>
                      <Input {...p} {...register("city")} list="ss-cities" maxLength={80} />
                      <datalist id="ss-cities">
                        {CITIES.map((c) => (
                          <option key={c} value={c} />
                        ))}
                      </datalist>
                    </>
                  )}
                </Field>
              </div>
            </fieldset>

            <fieldset className="space-y-4">
              <legend className="mb-1">
                <SectionLabel n={4}>Search & SEO</SectionLabel>
              </legend>
              <Field label="Tags" error={errors.tags?.message} hint="Words customers might search for (up to 15). Press Enter after each.">
                {(p) => (
                  <Controller
                    control={control}
                    name="tags"
                    render={({ field }) => (
                      <ChipInput id={p.id} describedBy={p["aria-describedby"]} invalid={p["aria-invalid"]} value={field.value} onChange={field.onChange} max={15} lowercase placeholder="e.g. gas refill" label="Tags" />
                    )}
                  />
                )}
              </Field>
              <Field label="SEO title" error={errors.seo_title?.message} hint={`${seoTitle.length}/70 · Optional. Shown in search engines.`}>
                {(p) => <Input {...p} {...register("seo_title")} maxLength={70} />}
              </Field>
              <Field label="SEO description" error={errors.seo_description?.message} hint={`${seoDesc.length}/170 · Optional.`}>
                {(p) => <Textarea {...p} {...register("seo_description")} rows={2} maxLength={170} />}
              </Field>
            </fieldset>

            {!suspended && (
              <fieldset className="space-y-3">
                <legend className="mb-1">
                  <SectionLabel n={5}>Visibility</SectionLabel>
                </legend>
                <div role="radiogroup" aria-label="Status" className="grid gap-2 sm:grid-cols-3">
                  {(
                    [
                      { v: "draft", t: "Draft", d: "Only you can see it." },
                      { v: "active", t: "Active", d: "Bookable once you are verified." },
                      { v: "paused", t: "Paused", d: "Hidden; existing bookings stay." },
                    ] as const
                  ).map((o) => (
                    <label key={o.v} className="flex cursor-pointer items-start gap-2.5 rounded-xl border border-line bg-paper px-3.5 py-3 has-[:checked]:border-jade has-[:checked]:bg-jade-soft/50">
                      <input type="radio" value={o.v} {...register("status")} className="mt-1 accent-jade" />
                      <span>
                        <span className="block text-sm font-medium">{o.t}</span>
                        <span className="block text-xs text-muted">{o.d}</span>
                      </span>
                    </label>
                  ))}
                </div>
              </fieldset>
            )}

            <FormError message={formError} />
            <div className="flex flex-wrap items-center justify-end gap-2 border-t border-line pt-5">
              {editing && isDirty && <span className="mr-auto text-xs text-tangerine-ink">Unsaved changes</span>}
              <Button variant="ghost" onClick={() => router.push("/provider/services")}>
                Cancel
              </Button>
              <Button type="submit" loading={save.isPending} icon={<Save size={16} />}>
                {editing ? "Save changes" : "Create service"}
              </Button>
            </div>
          </form>

          {listing ? (
            <ServiceImages listing={listing} />
          ) : (
            <p className="rounded-[var(--radius-card)] border border-dashed border-line-strong px-5 py-4 text-sm text-muted">Photos can be added after the service is created.</p>
          )}
        </div>

        <div className="lg:sticky lg:top-20">
          <AIDraftPanel
            getContext={() => {
              const v = getValues();
              return {
                title: v.title,
                category_id: v.category_id,
                duration_minutes: Number(v.duration_minutes) || undefined,
                price_cents: v.price ? takaToCents(v.price) : undefined,
                location_type: v.location_type,
              };
            }}
            onUse={onUse}
          />
        </div>
      </div>
    </div>
  );
}
