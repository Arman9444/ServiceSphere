"use client";

import { zodResolver } from "@hookform/resolvers/zod";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Controller, useForm, useWatch } from "react-hook-form";
import { z } from "@/lib/zod";
import { api } from "@/lib/api/client";
import { applyApiErrors } from "@/lib/api/forms";
import type { Category } from "@/lib/api/types";
import { CategoryIcon } from "@/lib/categories";
import { Button } from "@/components/ui/Button";
import { Field, FormError, Input, Select, Switch, Textarea } from "@/components/ui/Field";
import { useToast } from "@/components/ui/Toast";
import { useState } from "react";


const ICONS = ["snowflake", "zap", "droplets", "sparkles", "laptop", "smartphone", "refrigerator", "paintbrush", "bug", "graduation-cap", "scissors", "truck", "wrench"];

const schema = z.object({
  name: z.string().trim().min(2, "At least 2 characters").max(80),
  name_bn: z.string().trim().max(80),
  slug: z
    .string()
    .trim()
    .min(2, "Required")
    .max(80)
    .regex(/^[a-z0-9]+(?:-[a-z0-9]+)*$/, "Lowercase letters, digits and hyphens"),
  description: z.string().trim().max(500),
  icon: z.string(),
  keywords: z.string().max(2000),
  sort_order: z.number().int().min(0).max(1000),
  is_active: z.boolean(),
  parent_id: z.string(),
});

type Values = z.infer<typeof schema>;
const FIELDS = ["name", "name_bn", "slug", "description", "icon", "keywords", "sort_order", "is_active", "parent_id"] as const;

function slugify(s: string) {
  return s
    .toLowerCase()
    .replace(/&/g, "and")
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, 80);
}

export function CategoryForm({ category, categories, onDone }: { category: Category | null; categories: Category[]; onDone: () => void }) {
  const qc = useQueryClient();
  const toast = useToast();
  const [formError, setFormError] = useState<string | null>(null);
  const {
    register,
    handleSubmit,
    control,
    setError,
    setValue,
    formState: { errors, dirtyFields },
  } = useForm<Values>({
    resolver: zodResolver(schema),
    defaultValues: {
      name: category?.name ?? "",
      name_bn: category?.name_bn ?? "",
      slug: category?.slug ?? "",
      description: category?.description ?? "",
      icon: category?.icon ?? "wrench",
      keywords: category?.keywords.join(", ") ?? "",
      sort_order: category?.sort_order ?? (categories.length ? Math.max(...categories.map((c) => c.sort_order)) + 1 : 0),
      is_active: category?.is_active ?? true,
      parent_id: category?.parent_id ?? "",
    },
  });

  const mutation = useMutation({
    mutationFn: (v: Values) => {
      const body = {
        name: v.name,
        name_bn: v.name_bn,
        slug: v.slug,
        description: v.description,
        icon: v.icon,
        keywords: v.keywords
          .split(",")
          .map((k) => k.trim())
          .filter(Boolean),
        sort_order: v.sort_order,
        is_active: v.is_active,
        parent_id: v.parent_id || null,
      };
      return category ? api.put(`/admin/categories/${category.id}`, body) : api.post("/admin/categories", body);
    },
    onSuccess: () => {
      toast.success(category ? "Category saved" : "Category created");
      qc.invalidateQueries({ queryKey: ["admin", "categories"] });
      qc.invalidateQueries({ queryKey: ["categories"] });
      onDone();
    },
    onError: (e) => setFormError(applyApiErrors(e, setError, FIELDS)),
  });

  const icon = useWatch({ control, name: "icon" });
  const nameField = register("name");

  return (
    <form
      noValidate
      className="space-y-4"
      onSubmit={handleSubmit((v) => {
        setFormError(null);
        mutation.mutate(v);
      })}
    >
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label="Name (English)" required error={errors.name?.message}>
          {(p) => (
            <Input
              {...p}
              {...nameField}
              onChange={(e) => {
                void nameField.onChange(e);
                if (!category && !dirtyFields.slug) setValue("slug", slugify(e.target.value));
              }}
            />
          )}
        </Field>
        <Field label="Name (Bangla)" error={errors.name_bn?.message}>
          {(p) => <Input {...p} lang="bn" className="font-bangla" {...register("name_bn")} />}
        </Field>
        <Field label="Slug" required error={errors.slug?.message} hint="Used in URLs and search filters. Changing it breaks old links.">
          {(p) => <Input {...p} className="font-mono text-sm" {...register("slug")} />}
        </Field>
        <Field label="Parent category" error={errors.parent_id?.message}>
          {(p) => (
            <Select {...p} {...register("parent_id")}>
              <option value="">None (top level)</option>
              {categories
                .filter((c) => c.id !== category?.id)
                .map((c) => (
                  <option key={c.id} value={c.id}>
                    {c.name}
                  </option>
                ))}
            </Select>
          )}
        </Field>
      </div>
      <Field label="Description" error={errors.description?.message}>
        {(p) => <Textarea {...p} rows={2} maxLength={500} {...register("description")} />}
      </Field>
      <Field label="Search keywords" error={errors.keywords?.message} hint="Comma-separated, English and Bangla. These map problems to this category (e.g. “not cooling, compressor, এসি”).">
        {(p) => <Textarea {...p} rows={2} className="font-bangla" {...register("keywords")} />}
      </Field>
      <div className="grid gap-4 sm:grid-cols-[1fr_140px]">
        <fieldset>
          <legend className="mb-1.5 text-[13px] font-medium">Icon</legend>
          <div className="flex flex-wrap gap-1.5">
            {ICONS.map((name) => (
              <label key={name} className="cursor-pointer">
                <input type="radio" value={name} className="peer sr-only" {...register("icon")} />
                <span
                  title={name}
                  className={`inline-flex h-9 w-9 items-center justify-center rounded-full border transition-colors peer-focus-visible:outline peer-focus-visible:outline-2 peer-focus-visible:outline-tangerine ${
                    icon === name ? "border-ink bg-ink text-paper" : "border-line bg-paper-3 text-ink hover:border-ink/60"
                  }`}
                >
                  <CategoryIcon name={name} size={16} />
                  <span className="sr-only">{name}</span>
                </span>
              </label>
            ))}
          </div>
        </fieldset>
        <Field label="Sort order" error={errors.sort_order?.message}>
          {(p) => <Input {...p} type="number" min={0} className="font-mono" {...register("sort_order", { valueAsNumber: true })} />}
        </Field>
      </div>
      <Controller
        control={control}
        name="is_active"
        render={({ field }) => <Switch checked={field.value} onChange={field.onChange} label={field.value ? "Active — visible to customers" : "Inactive — hidden from customers"} />}
      />
      <FormError message={formError} />
      <div className="flex justify-end gap-2 border-t border-line pt-4">
        <Button variant="ghost" onClick={onDone}>
          Cancel
        </Button>
        <Button type="submit" loading={mutation.isPending}>
          {category ? "Save category" : "Create category"}
        </Button>
      </div>
    </form>
  );
}
