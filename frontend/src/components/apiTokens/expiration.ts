import { addDays, format, startOfDay } from "date-fns";

/** Longest lifetime the backend accepts for an API token */
export const MAX_TOKEN_LIFETIME_DAYS = 365;

/** Selectable expiration range: from tomorrow up to one year ahead (the default). */
export function expirationBounds(now: Date = new Date()) {
  const today = startOfDay(now);
  const max = addDays(today, MAX_TOKEN_LIFETIME_DAYS);
  return { min: addDays(today, 1), max, defaultDate: max };
}

/** Formats a date as the YYYY-MM-DD string expected by the API */
export function toExpiresOn(date: Date): string {
  return format(date, "yyyy-MM-dd");
}
