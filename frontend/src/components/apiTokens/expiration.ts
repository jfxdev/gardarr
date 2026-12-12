import { addDays, format, parse, startOfDay } from "date-fns";
import type { ApiTokenExpirationBounds } from "@/types/apiToken";

/** Longest lifetime the backend accepts for an API token */
export const MAX_TOKEN_LIFETIME_DAYS = 365;

export interface ExpirationRange {
  min: Date;
  max: Date;
  defaultDate: Date;
}

/**
 * Selectable expiration range computed from the browser clock: from tomorrow
 * up to one year ahead (the default). Only a fallback; the server's bounds
 * (application timezone) take precedence.
 */
export function expirationBounds(now: Date = new Date()): ExpirationRange {
  const today = startOfDay(now);
  const max = addDays(today, MAX_TOKEN_LIFETIME_DAYS);
  return { min: addDays(today, 1), max, defaultDate: max };
}

/** Formats a date as the YYYY-MM-DD string expected by the API */
export function toExpiresOn(date: Date): string {
  return format(date, "yyyy-MM-dd");
}

/** Converts the server's YYYY-MM-DD bounds into calendar dates */
export function boundsFromServer(bounds: ApiTokenExpirationBounds): ExpirationRange {
  const toDate = (value: string) => parse(value, "yyyy-MM-dd", new Date());
  return { min: toDate(bounds.min_date), max: toDate(bounds.max_date), defaultDate: toDate(bounds.default_date) };
}
