import { LOG } from "../logger.ts";

export type Result<T, E = Error | unknown> =
  | { ok: true; value: T }
  | { ok: false; error: E };

export function wrap<T>(fn: () => T): Result<T> {
  try {
    const result = fn();

    return {
      ok: true,
      value: result,
    };
  } catch (error) {
    LOG().error(error);

    return {
      ok: false,
      error: error,
    };
  }
}
