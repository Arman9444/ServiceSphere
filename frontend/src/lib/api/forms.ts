import type { FieldValues, Path, UseFormSetError } from "react-hook-form";
import { isApiError } from "./client";

/**
 * Maps the API's `error.fields` onto react-hook-form errors.
 * Returns the message to show at form level (non-field errors, or a summary).
 */
export function applyApiErrors<T extends FieldValues>(
  error: unknown,
  setError: UseFormSetError<T>,
  knownFields?: readonly string[],
): string | null {
  if (!isApiError(error)) {
    return error instanceof Error ? error.message : "Something went wrong.";
  }
  const fields = error.fields ?? {};
  const unmapped: string[] = [];
  let mapped = 0;
  for (const [name, message] of Object.entries(fields)) {
    if (!knownFields || knownFields.includes(name)) {
      setError(name as Path<T>, { type: "server", message: capitalise(message) });
      mapped++;
    } else {
      unmapped.push(`${humanise(name)} ${message}`);
    }
  }
  if (unmapped.length) return unmapped.map(capitalise).join(" · ");
  if (mapped > 0) return null;
  return error.message;
}

export function humanise(field: string): string {
  return field.replace(/_cents$/, "").replace(/_/g, " ");
}

function capitalise(s: string): string {
  return s ? s[0].toUpperCase() + s.slice(1) : s;
}

/** Best human message for any thrown value. */
export function errorMessage(error: unknown, fallback = "Something went wrong."): string {
  if (isApiError(error)) {
    if (error.fields && Object.keys(error.fields).length) {
      return Object.entries(error.fields)
        .map(([k, v]) => `${capitalise(humanise(k))} ${v}`)
        .join(" · ");
    }
    return error.message || fallback;
  }
  if (error instanceof Error) return error.message;
  return fallback;
}
