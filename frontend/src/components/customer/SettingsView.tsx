"use client";

import { zodResolver } from "@hookform/resolvers/zod";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { KeyRound, LogOut, Mail, Monitor, Smartphone, Trash2 } from "lucide-react";
import { useRouter } from "next/navigation";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { z } from "@/lib/zod";
import { api } from "@/lib/api/client";
import { applyApiErrors, errorMessage } from "@/lib/api/forms";
import type { Session, UserProfile } from "@/lib/api/types";
import { ME_KEY, useSession } from "@/lib/auth/session";
import { formatDateTime, formatRelative } from "@/lib/format";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { PageHeader, Panel } from "@/components/ui/Card";
import { Dialog } from "@/components/ui/Dialog";
import { Field, FormError, Input, Select, Textarea } from "@/components/ui/Field";
import { ErrorState, SkeletonRows } from "@/components/ui/States";
import { useToast } from "@/components/ui/Toast";

const PROFILE_KEY = ["me", "profile"] as const;

const profileSchema = z.object({
  full_name: z.string().trim().min(1, "Enter your name").max(120),
  phone: z
    .string()
    .trim()
    .max(20)
    .refine((v) => v === "" || /^\+?[\d\s-]{7,20}$/.test(v), "Enter a valid phone number, e.g. +8801712345678"),
  city: z.string().trim().max(80),
  address: z.string().trim().max(300),
  preferred_language: z.enum(["en", "bn"]),
});
type ProfileValues = z.infer<typeof profileSchema>;

function ProfileSection({ profile }: { profile: UserProfile }) {
  const qc = useQueryClient();
  const toast = useToast();
  const [formError, setFormError] = useState<string | null>(null);
  const isCustomer = profile.role === "customer";
  const form = useForm<ProfileValues>({
    resolver: zodResolver(profileSchema),
    defaultValues: {
      full_name: profile.full_name,
      phone: profile.phone ?? "",
      city: profile.city ?? "",
      address: profile.address ?? "",
      preferred_language: profile.preferred_language ?? "en",
    },
  });
  const { errors, isDirty } = form.formState;

  const m = useMutation({
    mutationFn: async (v: ProfileValues) => {
      // city / address / language are stored for customer accounts only.
      const body = isCustomer ? v : { full_name: v.full_name, phone: v.phone };
      return (await api.patch<UserProfile>("/me/profile", body)).data;
    },
    onSuccess: (p) => {
      toast.success("Profile saved");
      qc.setQueryData(PROFILE_KEY, p);
      qc.invalidateQueries({ queryKey: ME_KEY });
      form.reset(form.getValues());
    },
    onError: (e) => setFormError(applyApiErrors(e, form.setError, ["full_name", "phone", "city", "address", "preferred_language"])),
  });

  return (
    <Panel id="profile" eyebrow="01 — Profile" title="Your details">
      <form
        noValidate
        className="grid gap-4 sm:grid-cols-2"
        onSubmit={form.handleSubmit((v) => {
          setFormError(null);
          m.mutate(v);
        })}
      >
        <Field label="Full name" required error={errors.full_name?.message}>
          {(p) => <Input {...p} autoComplete="name" {...form.register("full_name")} />}
        </Field>
        <Field label="Phone" hint="Shared with providers for bookings only." error={errors.phone?.message}>
          {(p) => <Input {...p} type="tel" autoComplete="tel" placeholder="+8801…" {...form.register("phone")} />}
        </Field>
        <Field label="Email" hint="Contact support to change your sign-in email.">
          {(p) => <Input {...p} value={profile.email} readOnly disabled />}
        </Field>
        {isCustomer && (
          <>
            <Field label="Preferred language" hint="Used for emails and the assistant." error={errors.preferred_language?.message}>
              {(p) => (
                <Select {...p} {...form.register("preferred_language")}>
                  <option value="en">English</option>
                  <option value="bn" lang="bn" className="font-bangla">
                    বাংলা (Bangla)
                  </option>
                </Select>
              )}
            </Field>
            <Field label="City" error={errors.city?.message}>
              {(p) => <Input {...p} autoComplete="address-level2" {...form.register("city")} />}
            </Field>
            <Field label="Default service address" className="sm:col-span-2" error={errors.address?.message}>
              {(p) => <Textarea {...p} rows={2} autoComplete="street-address" {...form.register("address")} />}
            </Field>
          </>
        )}
        <div className="flex flex-wrap items-center gap-3 sm:col-span-2">
          <Button type="submit" loading={m.isPending} disabled={!isDirty}>
            Save changes
          </Button>
          {!isCustomer && <p className="text-xs text-muted">Business details live in your provider profile.</p>}
        </div>
        <div className="sm:col-span-2">
          <FormError message={formError} />
        </div>
      </form>
    </Panel>
  );
}

function VerificationSection({ profile }: { profile: UserProfile }) {
  const toast = useToast();
  const m = useMutation({
    mutationFn: () => api.post("/auth/resend-verification"),
    onSuccess: () => toast.success("Verification email sent", `Check ${profile.email}.`),
    onError: (e) => toast.error("Couldn’t send the email", errorMessage(e)),
  });
  return (
    <Panel eyebrow="02 — Email" title="Email verification">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="flex items-center gap-2 text-sm">
          <Mail size={16} className="text-muted" aria-hidden /> {profile.email}
          {profile.email_verified ? <Badge tone="jade">Verified</Badge> : <Badge tone="ochre">Not verified</Badge>}
        </p>
        {!profile.email_verified && (
          <Button size="sm" variant="outline" loading={m.isPending} onClick={() => m.mutate()}>
            Resend verification email
          </Button>
        )}
      </div>
    </Panel>
  );
}

const passwordSchema = z
  .object({
    current_password: z.string().min(1, "Enter your current password"),
    new_password: z
      .string()
      .min(10, "At least 10 characters")
      .max(128, "At most 128 characters")
      .regex(/\p{L}/u, "Include at least one letter")
      .regex(/[^\p{L}]/u, "Include a digit or a symbol"),
    confirm: z.string(),
  })
  .refine((v) => v.new_password === v.confirm, { path: ["confirm"], message: "Passwords don’t match" });
type PasswordValues = z.infer<typeof passwordSchema>;

function PasswordSection() {
  const toast = useToast();
  const qc = useQueryClient();
  const [formError, setFormError] = useState<string | null>(null);
  const form = useForm<PasswordValues>({ resolver: zodResolver(passwordSchema), defaultValues: { current_password: "", new_password: "", confirm: "" } });
  const { errors } = form.formState;
  const m = useMutation({
    mutationFn: (v: PasswordValues) => api.post("/auth/change-password", { current_password: v.current_password, new_password: v.new_password }),
    onSuccess: () => {
      toast.success("Password changed", "Your other sessions were signed out.");
      form.reset();
      qc.invalidateQueries({ queryKey: ["auth", "sessions"] });
    },
    onError: (e) => setFormError(applyApiErrors(e, form.setError, ["current_password", "new_password"])),
  });
  return (
    <Panel eyebrow="03 — Security" title="Change password">
      <form
        noValidate
        className="grid gap-4 sm:grid-cols-3"
        onSubmit={form.handleSubmit((v) => {
          setFormError(null);
          m.mutate(v);
        })}
      >
        <Field label="Current password" error={errors.current_password?.message}>
          {(p) => <Input {...p} type="password" autoComplete="current-password" {...form.register("current_password")} />}
        </Field>
        <Field label="New password" hint="10+ characters, letters and a digit or symbol." error={errors.new_password?.message}>
          {(p) => <Input {...p} type="password" autoComplete="new-password" {...form.register("new_password")} />}
        </Field>
        <Field label="Repeat new password" error={errors.confirm?.message}>
          {(p) => <Input {...p} type="password" autoComplete="new-password" {...form.register("confirm")} />}
        </Field>
        <div className="flex flex-wrap items-center gap-3 sm:col-span-3">
          <Button type="submit" icon={<KeyRound size={15} />} loading={m.isPending}>
            Update password
          </Button>
          <p className="text-xs text-muted">All other devices are signed out when your password changes.</p>
        </div>
        <div className="sm:col-span-3">
          <FormError message={formError} />
        </div>
      </form>
    </Panel>
  );
}

function deviceLabel(ua: string): { label: string; mobile: boolean } {
  const mobile = /Mobile|Android|iPhone|iPad/i.test(ua);
  const browser = /Edg\//.test(ua) ? "Edge" : /Chrome\//.test(ua) ? "Chrome" : /Firefox\//.test(ua) ? "Firefox" : /Safari\//.test(ua) ? "Safari" : /curl/i.test(ua) ? "API client (curl)" : "Browser";
  const os = /Windows/.test(ua) ? "Windows" : /Mac OS X/.test(ua) ? "macOS" : /Android/.test(ua) ? "Android" : /iPhone|iPad/.test(ua) ? "iOS" : /Linux/.test(ua) ? "Linux" : "";
  return { label: os ? `${browser} on ${os}` : browser, mobile };
}

function SessionsSection() {
  const qc = useQueryClient();
  const toast = useToast();
  const router = useRouter();
  const q = useQuery({ queryKey: ["auth", "sessions"], queryFn: async () => (await api.get<Session[]>("/auth/sessions")).data ?? [] });
  const revoke = useMutation({
    mutationFn: (id: string) => api.del(`/auth/sessions/${id}`),
    onSuccess: () => {
      toast.success("Session signed out");
      qc.invalidateQueries({ queryKey: ["auth", "sessions"] });
    },
    onError: (e) => toast.error("Couldn’t revoke the session", errorMessage(e)),
  });
  const all = useMutation({
    mutationFn: () => api.post("/auth/logout-all"),
    onSuccess: () => {
      qc.setQueryData(ME_KEY, null);
      qc.clear();
      router.replace("/login");
    },
    onError: (e) => toast.error("Couldn’t sign out everywhere", errorMessage(e)),
  });
  return (
    <Panel
      eyebrow="04 — Devices"
      title="Active sessions"
      actions={
        <Button size="sm" variant="outline" icon={<LogOut size={14} />} loading={all.isPending} onClick={() => all.mutate()}>
          Sign out everywhere
        </Button>
      }
      bodyClassName="p-2"
    >
      {q.isPending ? (
        <SkeletonRows rows={2} className="p-3" />
      ) : q.isError ? (
        <ErrorState error={q.error} className="m-3" />
      ) : (
        <ul className="divide-y divide-line/70">
          {(q.data ?? []).map((s) => {
            const d = deviceLabel(s.user_agent);
            const Icon = d.mobile ? Smartphone : Monitor;
            return (
              <li key={s.id} className="flex flex-wrap items-center justify-between gap-3 px-3 py-3">
                <div className="flex min-w-0 items-start gap-3">
                  <Icon size={18} className="mt-0.5 shrink-0 text-muted" aria-hidden />
                  <div className="min-w-0">
                    <p className="flex flex-wrap items-center gap-2 text-sm font-medium">
                      {d.label}
                      {s.current && <Badge tone="jade">This device</Badge>}
                    </p>
                    <p className="text-xs text-muted">
                      <span className="font-mono">{s.ip}</span> · signed in {formatDateTime(s.created_at)} · active {formatRelative(s.last_seen_at)}
                    </p>
                  </div>
                </div>
                {!s.current && (
                  <Button size="sm" variant="ghost" loading={revoke.isPending && revoke.variables === s.id} onClick={() => revoke.mutate(s.id)}>
                    Sign out
                  </Button>
                )}
              </li>
            );
          })}
        </ul>
      )}
    </Panel>
  );
}

function DeleteAccountSection() {
  const qc = useQueryClient();
  const router = useRouter();
  const [open, setOpen] = useState(false);
  const [password, setPassword] = useState("");
  const [confirm, setConfirm] = useState("");
  const [error, setError] = useState<string | null>(null);
  const m = useMutation({
    mutationFn: () => api.post("/me/delete-account", { password }),
    onSuccess: () => {
      qc.setQueryData(ME_KEY, null);
      qc.clear();
      router.replace("/");
    },
    onError: (e) => setError(errorMessage(e)),
  });
  const close = () => {
    setOpen(false);
    setPassword("");
    setConfirm("");
    setError(null);
  };
  return (
    <section aria-labelledby="danger-title" className="rounded-[var(--radius-card)] border border-brick/30 bg-brick-soft/30 p-5">
      <p className="eyebrow !text-brick">05 — Danger zone</p>
      <h2 id="danger-title" className="mt-1 font-display text-2xl">
        Delete account
      </h2>
      <p className="mt-1 max-w-xl text-sm text-ink/80">
        Your personal details are anonymised and you are signed out everywhere. Booking and payment records are kept (anonymised) for accounting. This cannot be undone.
      </p>
      <Button className="mt-4" variant="danger" icon={<Trash2 size={15} />} onClick={() => setOpen(true)}>
        Delete my account
      </Button>
      <Dialog
        open={open}
        onClose={close}
        title="Delete your account?"
        description="Type DELETE and your password to confirm."
        footer={
          <>
            <Button variant="ghost" onClick={close}>
              Keep my account
            </Button>
            <Button variant="danger" disabled={confirm !== "DELETE" || !password} loading={m.isPending} onClick={() => m.mutate()}>
              Permanently delete
            </Button>
          </>
        }
      >
        <div className="space-y-4">
          <Field label='Type "DELETE"'>{(p) => <Input {...p} value={confirm} onChange={(e) => setConfirm(e.target.value)} autoComplete="off" />}</Field>
          <Field label="Password">{(p) => <Input {...p} type="password" autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} />}</Field>
          <FormError message={error} />
        </div>
      </Dialog>
    </section>
  );
}

export function SettingsView() {
  const { user } = useSession();
  const q = useQuery({ queryKey: PROFILE_KEY, queryFn: async () => (await api.get<UserProfile>("/me/profile")).data });
  return (
    <div className="space-y-5">
      <PageHeader eyebrow="Account" title="Settings" description={user ? `Signed in as ${user.email}` : undefined} />
      {q.isPending ? (
        <SkeletonRows rows={4} />
      ) : q.isError ? (
        <ErrorState error={q.error} retry={() => void q.refetch()} />
      ) : q.data ? (
        <>
          <ProfileSection key={q.data.id} profile={q.data} />
          <VerificationSection profile={q.data} />
        </>
      ) : null}
      <PasswordSection />
      <SessionsSection />
      <DeleteAccountSection />
    </div>
  );
}
