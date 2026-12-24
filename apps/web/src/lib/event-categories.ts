import type { EventCategory } from "@/types";

// Display metadata for the canonical category slugs the backend exposes on
// events. Colors stay inside the blue/slate palette: `color` is the accent
// used for dots and bar fills, `bg` + `text` form the soft chip treatment.
export interface EventCategoryMeta {
  value: EventCategory;
  label: string;
  color: string;
  bg: string;
  text: string;
}

export const DEFAULT_EVENT_CATEGORY: EventCategory = "other";

const OTHER: EventCategoryMeta = {
  value: "other",
  label: "Other",
  color: "#64748B",
  bg: "#EDF1F7",
  text: "#5F6B7E",
};

export const EVENT_CATEGORIES: EventCategoryMeta[] = [
  { value: "music", label: "Music", color: "#2450D9", bg: "#E7EEFF", text: "#2450D9" },
  { value: "conference", label: "Conference", color: "#16224A", bg: "#EDF1F7", text: "#16224A" },
  { value: "workshop", label: "Workshop", color: "#0F766E", bg: "#E6F4F1", text: "#0F766E" },
  { value: "sports", label: "Sports", color: "#2E9E5B", bg: "#E4F5EA", text: "#1D7A45" },
  { value: "festival", label: "Festival", color: "#C2410C", bg: "#FDEBE3", text: "#C2410C" },
  { value: "theater", label: "Theater", color: "#7C3AED", bg: "#F1E9FD", text: "#7C3AED" },
  { value: "community", label: "Community", color: "#B45309", bg: "#FBF1E0", text: "#B45309" },
  OTHER,
];

// Older responses have no category at all, and a future slug may appear before
// the frontend knows it — both degrade to "other" instead of rendering blank.
export function getEventCategory(value?: string): EventCategoryMeta {
  if (!value) return OTHER;
  return EVENT_CATEGORIES.find((c) => c.value === value) ?? OTHER;
}
