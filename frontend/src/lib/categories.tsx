import { createElement } from "react";
import {
  Bug,
  Droplets,
  GraduationCap,
  Laptop,
  Paintbrush,
  Refrigerator,
  Scissors,
  Smartphone,
  Snowflake,
  Sparkles,
  Truck,
  Wrench,
  Zap,
  type LucideIcon,
} from "lucide-react";

/** Maps the API's `category.icon` names to lucide icons. */
const ICONS: Record<string, LucideIcon> = {
  snowflake: Snowflake,
  zap: Zap,
  droplets: Droplets,
  sparkles: Sparkles,
  laptop: Laptop,
  smartphone: Smartphone,
  refrigerator: Refrigerator,
  paintbrush: Paintbrush,
  bug: Bug,
  "graduation-cap": GraduationCap,
  scissors: Scissors,
  truck: Truck,
};

export function categoryIcon(name: string | undefined | null): LucideIcon {
  return (name && ICONS[name]) || Wrench;
}

export function CategoryIcon({ name, size = 18, className }: { name?: string | null; size?: number; className?: string }) {
  return createElement(categoryIcon(name), { size, className, "aria-hidden": true, strokeWidth: 1.6 });
}
