"use client";

import Link from "next/link";
import { DashboardSidebar } from "@/components/layout/sidebar";
import { useAuth } from "@/lib/auth-context";
import { AdminEventsView } from "@/components/events/admin-events-view";
import { EoEventsView } from "@/components/events/eo-events-view";

export default function DashboardEventsPage() {
  const { user, hydrated, isEO, isAdmin } = useAuth();

  if (!hydrated) return null;
  if (!user) return null;
  if (!isEO && !isAdmin) {
    return (
      <div className="max-w-2xl mx-auto py-20 text-center">
        <p className="text-[15px] font-bold text-[#16224A] mb-2">Only organizers and admins can access this page</p>
        <Link href="/dashboard" className="text-[#2450D9] text-sm font-bold hover:underline">
          Back to dashboard &rarr;
        </Link>
      </div>
    );
  }

  return (
    <div className="flex gap-8 items-start">
      <DashboardSidebar />
      <main className="flex-1 min-w-0">
        {isAdmin ? <AdminEventsView /> : <EoEventsView />}
      </main>
    </div>
  );
}
