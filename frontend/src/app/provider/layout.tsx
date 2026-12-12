import { AppShell } from "@/components/layout/AppShell";

export default function ProviderLayout({ children }: { children: React.ReactNode }) {
  return <AppShell>{children}</AppShell>;
}
