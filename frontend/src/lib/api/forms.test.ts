import { describe, expect, it, vi } from "vitest";
import { ApiError } from "./client";
import { applyApiErrors, errorMessage } from "./forms";

describe("applyApiErrors", () => {
  it("maps API field errors onto react-hook-form fields", () => {
    const setError = vi.fn();
    const err = new ApiError({ status: 422, code: "validation_failed", message: "Some fields are invalid.", fields: { email: "is already registered", password: "is too short" } });
    const msg = applyApiErrors(err, setError, ["email", "password"]);
    expect(msg).toBeNull();
    expect(setError).toHaveBeenCalledWith("email", { type: "server", message: "Is already registered" });
    expect(setError).toHaveBeenCalledWith("password", { type: "server", message: "Is too short" });
  });

  it("returns unknown fields as a form-level message", () => {
    const setError = vi.fn();
    const err = new ApiError({ status: 422, code: "validation_failed", message: "x", fields: { starts_at: "is in the past" } });
    expect(applyApiErrors(err, setError, ["address"])).toBe("Starts at is in the past");
    expect(setError).not.toHaveBeenCalled();
  });

  it("falls back to the API message for non-field errors", () => {
    const err = new ApiError({ status: 409, code: "slot_unavailable", message: "That time slot is no longer available." });
    expect(applyApiErrors(err, vi.fn())).toBe("That time slot is no longer available.");
    expect(errorMessage(err)).toBe("That time slot is no longer available.");
  });
});
