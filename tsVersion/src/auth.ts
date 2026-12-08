// Passwords, session tokens and login throttle. Twin of internal/auth in Go.
import bcrypt from "bcryptjs";
import { createHash, randomBytes } from "node:crypto";

export const SESSION_TTL_MS = 14 * 24 * 60 * 60 * 1000;
const COST = 12;

export const MIN_PASSWORD_LEN = 10;
export const MAX_PASSWORD_LEN = 72; // bcrypt limit, in bytes

/** Returns an error message, or null when the password is acceptable. */
export function validateNewPassword(next: string, current: string, email: string): string | null {
  const bytes = Buffer.byteLength(next);
  if (next.length < MIN_PASSWORD_LEN) return `la contraseña debe tener al menos ${MIN_PASSWORD_LEN} caracteres`;
  if (bytes > MAX_PASSWORD_LEN) return `la contraseña no puede superar ${MAX_PASSWORD_LEN} bytes`;
  if (next === current) return "la nueva contraseña debe ser distinta de la actual";
  if (next.toLowerCase() === email.toLowerCase()) return "la contraseña no puede ser tu correo";
  return null;
}

export const hashPassword = (pw: string) => bcrypt.hash(pw, COST);
export const checkPassword = (hash: string, pw: string) => bcrypt.compare(pw, hash);

// Spend the same time when the email is unknown (avoid user enumeration by timing).
const dummyHash = bcrypt.hashSync("compte-dummy", COST);
export const burnTime = (pw: string) => bcrypt.compare(pw, dummyHash);

export const hashToken = (token: string) => createHash("sha256").update(token).digest("hex");

/** Random cookie token + the hash we store in the DB. */
export function newToken(): { token: string; hash: string } {
  const token = randomBytes(32).toString("base64url");
  return { token, hash: hashToken(token) };
}

/** Max N failures per key within a time window. */
export class Throttle {
  private fails = new Map<string, number[]>();
  constructor(
    private readonly max: number,
    private readonly windowMs: number,
    private readonly now: () => number = Date.now,
  ) {}

  private recent(key: string): number[] {
    const cut = this.now() - this.windowMs;
    const kept = (this.fails.get(key) ?? []).filter((t) => t > cut);
    if (kept.length) this.fails.set(key, kept);
    else this.fails.delete(key);
    return kept;
  }

  blocked(key: string): boolean {
    return this.recent(key).length >= this.max;
  }

  fail(key: string): void {
    this.fails.set(key, [...this.recent(key), this.now()]);
  }

  reset(key: string): void {
    this.fails.delete(key);
  }
}
