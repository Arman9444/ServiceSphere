"use client";

import { zodResolver } from "@hookform/resolvers/zod";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { motion } from "motion/react";
import { CheckCircle2, CircleAlert, Eye, EyeOff, MailCheck } from "lucide-react";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { useEffect, useRef, useState } from "react";
import { useForm, useWatch } from "react-hook-form";
import { z } from "@/lib/zod";
import { api } from "@/lib/api/client";
import { applyApiErrors, errorMessage } from "@/lib/api/forms";
import type { AuthUser, Role } from "@/lib/api/types";
import { homeFor, safeNext } from "@/lib/auth/access";
import { ME_KEY, useSession } from "@/lib/auth/session";
import { Button, ButtonLink } from "@/components/ui/Button";
import { Field, FormError, Input } from "@/components/ui/Field";
import { Segmented } from "@/components/ui/Misc";
import { OrbitLoader } from "@/components/ui/OrbitLoader";

interface AuthResponse {
  user: AuthUser;
  tokens?: { session_id?: string };
  session_id?: string;
}

/** Same rule as the API: ≥10 characters with a letter and a digit or symbol. */
export const passwordSchema = z
  .string()
  .min(10, "Use at least 10 characters")
  .max(128, "Use at most 128 characters")
  .refine((v) => /\p{L}/u.test(v) && /[^\p{L}]/u.test(v), "Mix letters with at least one number or symbol");

function useAfterAuth() {
  const qc = useQueryClient();
  const router = useRouter();
  const params = useSearchParams();
  return (res: AuthResponse, fallback?: string) => {
    qc.setQueryData(ME_KEY, { user: res.user, session_id: res.tokens?.session_id ?? res.session_id ?? null });
    qc.removeQueries({ predicate: (q) => q.queryKey[0] !== "auth" });
    const next = safeNext(params.get("next"));
    router.replace(next ?? fallback ?? homeFor(res.user.role));
    router.refresh();
  };
}

function PasswordInput(props: React.ComponentProps<typeof Input>) {
  const [show, setShow] = useState(false);
  return (
    <div className="relative">
      <Input {...props} type={show ? "text" : "password"} className="pr-11" />
      <button
        type="button"
        onClick={() => setShow((v) => !v)}
        aria-label={show ? "Hide password" : "Show password"}
        className="absolute right-1.5 top-1/2 inline-flex h-8 w-8 -translate-y-1/2 items-center justify-center rounded-full text-muted hover:bg-paper-2 hover:text-ink"
      >
        {show ? <EyeOff size={16} /> : <Eye size={16} />}
      </button>
    </div>
  );
}

function Heading({ eyebrow, title, sub }: { eyebrow: string; title: React.ReactNode; sub?: React.ReactNode }) {
  return (
    <div className="mb-8">
      <p className="eyebrow">{eyebrow}</p>
      <h1 className="mt-2 font-display text-[2.6rem] leading-[1.02]">{title}</h1>
      {sub && <p className="mt-2 text-muted">{sub}</p>}
    </div>
  );
}

// ───────────────────────── Login ─────────────────────────

const loginSchema = z.object({
  email: z.string().trim().email("Enter a valid email"),
  password: z.string().min(1, "Enter your password"),
});
type LoginValues = z.infer<typeof loginSchema>;

const DEMO_ACCOUNTS = [
  { label: "Customer", email: "ayesha@demo.servicesphere.local" },
  { label: "Provider", email: "techmedic@demo.servicesphere.local" },
  { label: "Provider", email: "coolbreeze@demo.servicesphere.local" },
  { label: "Admin", email: "admin@demo.servicesphere.local" },
];

export function LoginForm() {
  const afterAuth = useAfterAuth();
  const params = useSearchParams();
  const [formError, setFormError] = useState<string | null>(null);
  const form = useForm<LoginValues>({ resolver: zodResolver(loginSchema), defaultValues: { email: "", password: "" } });
  const meta = useQuery({
    queryKey: ["meta"],
    queryFn: async () => (await api.get<{ environment?: string }>("/meta")).data,
    staleTime: 300_000,
  });

  const login = useMutation({
    mutationFn: async (v: LoginValues) => (await api.post<AuthResponse>("/auth/login", v)).data,
    onSuccess: (res) => afterAuth(res),
    onError: (e) => setFormError(applyApiErrors(e, form.setError, ["email", "password"])),
  });

  const expired = params.get("reason") === "expired";

  return (
    <div>
      <Heading eyebrow="Welcome back" title={<>Sign in to <em>ServiceSphere</em></>} sub="Bookings, your workspace or the admin console — one sign-in." />
      {expired && <FormError message="Your session ended. Please sign in again." />}
      <form
        noValidate
        onSubmit={form.handleSubmit((v) => {
          setFormError(null);
          login.mutate(v);
        })}
        className="space-y-4"
      >
        <Field label="Email" error={form.formState.errors.email?.message} required>
          {(p) => <Input {...p} type="email" autoComplete="email" inputMode="email" {...form.register("email")} />}
        </Field>
        <Field label="Password" error={form.formState.errors.password?.message} required>
          {(p) => <PasswordInput {...p} autoComplete="current-password" {...form.register("password")} />}
        </Field>
        <div className="flex justify-end">
          <Link href="/forgot-password" className="text-sm text-muted underline-offset-4 hover:text-ink hover:underline">
            Forgot password?
          </Link>
        </div>
        <FormError message={formError} />
        <Button type="submit" size="lg" className="w-full" loading={login.isPending}>
          Sign in
        </Button>
      </form>
      <p className="mt-6 text-center text-sm text-muted">
        New here?{" "}
        <Link href={`/register${params.get("next") ? `?next=${encodeURIComponent(params.get("next")!)}` : ""}`} className="font-medium text-ink underline underline-offset-4 hover:text-jade">
          Create an account
        </Link>
      </p>
      {meta.data?.environment === "development" && (
        <details className="mt-8 rounded-2xl border border-dashed border-line-strong px-4 py-3 text-sm">
          <summary className="cursor-pointer font-medium">Demo accounts (development server)</summary>
          <p className="mt-2 text-xs text-muted">Seeded accounts share the demo password documented in the project README.</p>
          <ul className="mt-2 space-y-1">
            {DEMO_ACCOUNTS.map((a) => (
              <li key={a.email}>
                <button
                  type="button"
                  className="flex w-full items-center justify-between gap-3 rounded-lg px-2 py-1.5 text-left hover:bg-paper-2"
                  onClick={() => {
                    form.setValue("email", a.email, { shouldValidate: true });
                    form.setFocus("password");
                  }}
                >
                  <span className="font-mono text-xs">{a.email}</span>
                  <span className="eyebrow">{a.label}</span>
                </button>
              </li>
            ))}
          </ul>
        </details>
      )}
    </div>
  );
}

// ───────────────────────── Register ─────────────────────────

const registerSchema = z
  .object({
    role: z.enum(["customer", "provider"]),
    full_name: z.string().trim().min(2, "Enter your name").max(120),
    email: z.string().trim().email("Enter a valid email"),
    password: passwordSchema,
    phone: z.string().trim().max(32).optional().or(z.literal("")),
    business_name: z.string().trim().max(120).optional().or(z.literal("")),
    city: z.string().trim().max(80).optional().or(z.literal("")),
  })
  .superRefine((v, ctx) => {
    if (v.role === "provider") {
      if (!v.business_name || v.business_name.length < 2) ctx.addIssue({ code: "custom", path: ["business_name"], message: "Enter your business name" });
      if (!v.city) ctx.addIssue({ code: "custom", path: ["city"], message: "Enter the city you work in" });
    }
  });
type RegisterValues = z.infer<typeof registerSchema>;

export function RegisterForm() {
  const params = useSearchParams();
  const afterAuth = useAfterAuth();
  const [formError, setFormError] = useState<string | null>(null);
  const initialRole: Role = params.get("role") === "provider" ? "provider" : "customer";
  const form = useForm<RegisterValues>({
    resolver: zodResolver(registerSchema),
    defaultValues: { role: initialRole as "customer" | "provider", full_name: "", email: "", password: "", phone: "", business_name: "", city: "Dhaka" },
  });
  const role = useWatch({ control: form.control, name: "role" });

  const register = useMutation({
    mutationFn: async (v: RegisterValues) => {
      const body = {
        role: v.role,
        full_name: v.full_name,
        email: v.email,
        password: v.password,
        phone: v.phone || undefined,
        city: v.city || undefined,
        business_name: v.role === "provider" ? v.business_name : undefined,
      };
      return (await api.post<AuthResponse>("/auth/register", body)).data;
    },
    onSuccess: (res) => afterAuth(res, res.user.role === "provider" ? "/provider/verification" : "/dashboard"),
    onError: (e) => setFormError(applyApiErrors(e, form.setError, ["full_name", "email", "password", "phone", "business_name", "city", "role"])),
  });

  return (
    <div>
      <Heading
        eyebrow="Create an account"
        title={role === "provider" ? <>Offer your services</> : <>Book trusted help</>}
        sub={role === "provider" ? "Set up your business, get verified, and receive requests with real slots." : "Describe a problem, pick a real slot, pay after the provider accepts."}
      />
      <div className="mb-6">
        <Segmented
          label="Account type"
          value={role}
          onChange={(v) => form.setValue("role", v, { shouldValidate: false })}
          options={[
            { value: "customer", label: "I need a service" },
            { value: "provider", label: "I provide services" },
          ]}
        />
      </div>
      <form
        noValidate
        onSubmit={form.handleSubmit((v) => {
          setFormError(null);
          register.mutate(v);
        })}
        className="space-y-4"
      >
        <Field label="Full name" error={form.formState.errors.full_name?.message} required>
          {(p) => <Input {...p} autoComplete="name" {...form.register("full_name")} />}
        </Field>
        {role === "provider" && (
          <motion.div initial={{ opacity: 0, height: 0 }} animate={{ opacity: 1, height: "auto" }} className="grid gap-4 sm:grid-cols-[1.4fr_1fr]">
            <Field label="Business name" error={form.formState.errors.business_name?.message} required>
              {(p) => <Input {...p} autoComplete="organization" {...form.register("business_name")} />}
            </Field>
            <Field label="City" error={form.formState.errors.city?.message} required>
              {(p) => <Input {...p} autoComplete="address-level2" {...form.register("city")} />}
            </Field>
          </motion.div>
        )}
        <Field label="Email" error={form.formState.errors.email?.message} required>
          {(p) => <Input {...p} type="email" autoComplete="email" inputMode="email" {...form.register("email")} />}
        </Field>
        <Field label="Password" hint="At least 10 characters, mixing letters with a number or symbol." error={form.formState.errors.password?.message} required>
          {(p) => <PasswordInput {...p} autoComplete="new-password" {...form.register("password")} />}
        </Field>
        <Field label="Phone" hint="Optional — shared with providers only for confirmed bookings." error={form.formState.errors.phone?.message}>
          {(p) => <Input {...p} type="tel" autoComplete="tel" inputMode="tel" {...form.register("phone")} />}
        </Field>
        <FormError message={formError} />
        <Button type="submit" size="lg" className="w-full" loading={register.isPending}>
          {role === "provider" ? "Create provider account" : "Create account"}
        </Button>
        <p className="text-xs text-muted">We’ll email a verification link. Providers are reviewed by a person before their services appear in search.</p>
      </form>
      <p className="mt-6 text-center text-sm text-muted">
        Already have an account?{" "}
        <Link href="/login" className="font-medium text-ink underline underline-offset-4 hover:text-jade">
          Sign in
        </Link>
      </p>
    </div>
  );
}

// ───────────────────────── Forgot / reset ─────────────────────────

const forgotSchema = z.object({ email: z.string().trim().email("Enter a valid email") });

export function ForgotPasswordForm() {
  const [sent, setSent] = useState<string | null>(null);
  const [formError, setFormError] = useState<string | null>(null);
  const form = useForm<z.infer<typeof forgotSchema>>({ resolver: zodResolver(forgotSchema), defaultValues: { email: "" } });
  const m = useMutation({
    mutationFn: async (v: { email: string }) => api.post("/auth/forgot-password", v),
    onSuccess: (_r, v) => setSent(v.email),
    onError: (e) => setFormError(applyApiErrors(e, form.setError, ["email"])),
  });

  if (sent) {
    return (
      <div role="status">
        <MailCheck size={32} className="text-jade" aria-hidden />
        <Heading eyebrow="Check your inbox" title="If the account exists, a link is on its way" sub={<>We sent reset instructions to <strong className="text-ink">{sent}</strong>. The link expires soon, so use it shortly.</>} />
        <ButtonLink href="/login" variant="outline">
          Back to sign in
        </ButtonLink>
      </div>
    );
  }
  return (
    <div>
      <Heading eyebrow="Password help" title="Reset your password" sub="Enter your account email and we’ll send a reset link." />
      <form noValidate onSubmit={form.handleSubmit((v) => m.mutate(v))} className="space-y-4">
        <Field label="Email" error={form.formState.errors.email?.message} required>
          {(p) => <Input {...p} type="email" autoComplete="email" {...form.register("email")} />}
        </Field>
        <FormError message={formError} />
        <Button type="submit" size="lg" className="w-full" loading={m.isPending}>
          Send reset link
        </Button>
      </form>
      <p className="mt-6 text-center text-sm text-muted">
        <Link href="/login" className="underline underline-offset-4 hover:text-ink">
          Back to sign in
        </Link>
      </p>
    </div>
  );
}

const resetSchema = z
  .object({ password: passwordSchema, confirm: z.string() })
  .refine((v) => v.password === v.confirm, { path: ["confirm"], message: "Passwords don’t match" });

export function ResetPasswordForm() {
  const params = useSearchParams();
  const token = params.get("token") ?? "";
  const [done, setDone] = useState(false);
  const [formError, setFormError] = useState<string | null>(null);
  const form = useForm<z.infer<typeof resetSchema>>({ resolver: zodResolver(resetSchema), defaultValues: { password: "", confirm: "" } });
  const m = useMutation({
    mutationFn: async (v: { password: string }) => api.post("/auth/reset-password", { token, password: v.password }),
    onSuccess: () => setDone(true),
    onError: (e) => setFormError(applyApiErrors(e, form.setError, ["password"])),
  });

  if (!token) {
    return (
      <div>
        <Heading eyebrow="Password reset" title="This link is incomplete" sub="The reset token is missing. Request a new link and open it from the email." />
        <ButtonLink href="/forgot-password">Request a new link</ButtonLink>
      </div>
    );
  }
  if (done) {
    return (
      <div role="status">
        <CheckCircle2 size={32} className="text-jade" aria-hidden />
        <Heading eyebrow="All set" title="Your password was changed" sub="Other sessions were signed out for safety. Sign in with your new password." />
        <ButtonLink href="/login">Sign in</ButtonLink>
      </div>
    );
  }
  return (
    <div>
      <Heading eyebrow="Password reset" title="Choose a new password" />
      <form noValidate onSubmit={form.handleSubmit((v) => m.mutate(v))} className="space-y-4">
        <Field label="New password" hint="At least 10 characters, mixing letters with a number or symbol." error={form.formState.errors.password?.message} required>
          {(p) => <PasswordInput {...p} autoComplete="new-password" {...form.register("password")} />}
        </Field>
        <Field label="Confirm password" error={form.formState.errors.confirm?.message} required>
          {(p) => <PasswordInput {...p} autoComplete="new-password" {...form.register("confirm")} />}
        </Field>
        <FormError message={formError} />
        <Button type="submit" size="lg" className="w-full" loading={m.isPending}>
          Save new password
        </Button>
      </form>
    </div>
  );
}

// ───────────────────────── Verify email ─────────────────────────

export function VerifyEmail() {
  const params = useSearchParams();
  const token = params.get("token") ?? "";
  const { user } = useSession();
  const qc = useQueryClient();
  const started = useRef(false);
  const verify = useMutation({
    mutationFn: async () => api.post("/auth/verify-email", { token }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ME_KEY }),
  });
  const resend = useMutation({ mutationFn: async () => api.post("/auth/resend-verification") });

  useEffect(() => {
    if (token && !started.current) {
      started.current = true;
      verify.mutate();
    }
  }, [token, verify]);

  if (!token) {
    return (
      <div>
        <Heading eyebrow="Email verification" title="This link is incomplete" sub="The verification token is missing. Open the link from your email again, or request a new one." />
        {user && (
          <Button onClick={() => resend.mutate()} loading={resend.isPending} disabled={resend.isSuccess}>
            {resend.isSuccess ? "New link sent" : "Send a new link"}
          </Button>
        )}
      </div>
    );
  }

  return (
    <div aria-live="polite">
      {verify.isPending || verify.isIdle ? (
        <div className="flex items-center gap-3 text-muted">
          <OrbitLoader size={24} /> Verifying your email…
        </div>
      ) : verify.isSuccess ? (
        <div>
          <CheckCircle2 size={32} className="text-jade" aria-hidden />
          <Heading eyebrow="Email verified" title="Thanks — you’re verified" sub="Your email address is confirmed." />
          <ButtonLink href={user ? homeFor(user.role) : "/login"}>{user ? "Continue" : "Sign in"}</ButtonLink>
        </div>
      ) : (
        <div>
          <CircleAlert size={32} className="text-brick" aria-hidden />
          <Heading eyebrow="Email verification" title="We couldn’t verify this link" sub={errorMessage(verify.error, "The link may have expired or already been used.")} />
          <div className="flex flex-wrap gap-2">
            {user ? (
              <Button onClick={() => resend.mutate()} loading={resend.isPending} disabled={resend.isSuccess}>
                {resend.isSuccess ? "New link sent" : "Send a new link"}
              </Button>
            ) : (
              <ButtonLink href="/login?next=/settings">Sign in to request a new link</ButtonLink>
            )}
          </div>
        </div>
      )}
    </div>
  );
}
