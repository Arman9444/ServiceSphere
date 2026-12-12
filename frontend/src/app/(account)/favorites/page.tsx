import type { Metadata } from "next";
import { FavoritesView } from "@/components/customer/FavoritesView";

export const metadata: Metadata = { title: "Favourites" };

export default function FavoritesPage() {
  return <FavoritesView />;
}
