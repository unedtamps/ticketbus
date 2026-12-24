"use client";

import { CreateEventForm } from "@/components/events/create-event-form";

export default function CreateEventPage() {
  return <CreateEventForm afterHref="/dashboard/events" afterLabel="My Events" centered />;
}
