import Link from "next/link";
import { Logo } from "@/components/brand/Logo";
import { OrbitSphere } from "@/components/brand/OrbitSphere";

export default function AuthLayout({ children }: { children: React.ReactNode }) {
  return (
    <div className="grid min-h-dvh lg:grid-cols-[minmax(0,1fr)_minmax(0,1.05fr)]">
      <aside className="on-ink relative hidden overflow-hidden bg-ink text-paper lg:flex lg:flex-col lg:justify-between lg:p-12">
        <Logo tone="paper" />
        <div className="relative mx-auto w-full max-w-[460px]">
          <OrbitSphere tone="dark" className="w-full" />
        </div>
        <div>
          <p className="font-display text-4xl leading-tight">
            Requests travel the network
            <br />
            <em className="text-tangerine">to the right provider.</em>
          </p>
          <p className="mt-3 max-w-sm text-sm text-paper/60">Verified providers, real availability, prices in taka — and AI that is always labelled.</p>
        </div>
      </aside>
      <div className="flex min-h-dvh flex-col">
        <div className="flex items-center justify-between px-5 py-5 sm:px-10 lg:hidden">
          <Logo />
        </div>
        <main id="main" className="flex flex-1 items-center justify-center px-5 py-10 sm:px-10">
          <div className="w-full max-w-[440px]">{children}</div>
        </main>
        <p className="px-5 pb-6 text-center text-xs text-muted sm:px-10">
          <Link href="/help" className="underline underline-offset-4 hover:text-ink">
            Help & policies
          </Link>{" "}
          · Demo environment — seeded data is labelled server-side.
        </p>
      </div>
    </div>
  );
}
