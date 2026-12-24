"use client";
import Link from "next/link";

import { DashboardSidebar } from "@/components/layout/sidebar";
import { useAuth } from "@/lib/auth-context";
import { AdminPayoutQueue } from "@/components/payouts/admin-payout-queue";
import { EoPayoutsView } from "@/components/payouts/eo-payouts-view";

export default function PayoutsPage() {
  const { user, hydrated, isAdmin, isEO } = useAuth();

  if (!hydrated) return null;
  if (!user) return null;

  if (isEO) {
    return (
      <div className="flex gap-8 items-start">
        <DashboardSidebar />
        <main className="flex-1 min-w-0">
          <EoPayoutsView />
        </main>
      </div>
    );
  }

  if (!isAdmin) {
    return (
      <div className="max-w-2xl mx-auto py-20 text-center">
        <p className="text-[15px] font-bold text-[#16224A] mb-2">Halaman khusus admin &amp; EO</p>
        <p className="text-sm text-[#6E7B96] mb-4">Akun kamu tidak punya akses ke halaman ini.</p>
        <Link href="/dashboard" className="text-[#2450D9] text-sm font-bold hover:underline">
          Kembali ke dashboard &rarr;
        </Link>
      </div>
    );
  }

  return (
    <div className="flex gap-8 items-start">
      <DashboardSidebar />

      <main className="flex-1 min-w-0">
        <h1 className="font-[family-name:var(--font-display)] text-3xl text-[#16224A] mb-1">
          Payouts
        </h1>
        <p className="text-sm text-[#6E7B96] mb-6">
          Pencairan ke penyelenggara. Payout ditahan selama masa komplain pembeli;
          yang ditandai masuk review manual menunggu keputusan admin.
        </p>

        <AdminPayoutQueue />
      </main>
    </div>
  );
}
