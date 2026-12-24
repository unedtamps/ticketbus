"use client";

import { DashboardSidebar } from "@/components/layout/sidebar";
import { CreateEventForm } from "@/components/events/create-event-form";

export default function DashboardCreateEventPage() {
  return (
    <div className="flex gap-8 items-start">
      <DashboardSidebar />
      <main className="flex-1 min-w-0">
        <CreateEventForm afterHref="/dashboard/events" afterLabel="My Events" />
      </main>
    </div>
  );
}
