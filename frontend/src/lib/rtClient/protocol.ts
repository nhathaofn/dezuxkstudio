import { z } from "zod/mini";
import type { ActionProgress } from "../../contracts/generated";

/** Runtime validation of server frames; static types come from contracts/generated.ts. */
const ErrorBodySchema = z.object({
  code: z.string().check(z.minLength(1)),
  message: z.string(),
  details: z.optional(z.record(z.string(), z.unknown())),
});

const ResponseFrameSchema = z.object({
  type: z.literal("response"),
  id: z.string(),
  success: z.boolean(),
  data: z.optional(z.unknown()),
  error: z.optional(ErrorBodySchema),
});

const EventFrameSchema = z.object({
  type: z.literal("event"),
  event: z.string().check(z.minLength(1)),
  ref_id: z.optional(z.string()),
  data: z.unknown(),
  timestamp: z.number(),
});

export const ServerFrameSchema = z.discriminatedUnion("type", [
  ResponseFrameSchema,
  EventFrameSchema,
]);

export type ServerFrame = z.infer<typeof ServerFrameSchema>;
export type ResponseFrame = z.infer<typeof ResponseFrameSchema>;
export type EventFrame = z.infer<typeof EventFrameSchema>;

export const ActionProgressSchema = z.object({
  percent: z.number(),
  message: z.string(),
  msg_key: z.optional(z.string()),
  msg_params: z.optional(z.record(z.string(), z.string())),
  heartbeat: z.optional(z.boolean()),
});

export const RuntimeConfigSchema = z.object({
  ws_url: z.string().check(z.minLength(1)),
  mode: z.optional(z.string()),
  version: z.optional(z.string()),
  action_timeout_ms: z.optional(z.int().check(z.positive())),
  long_action_timeout_ms: z.optional(z.int().check(z.positive())),
  ping_interval_ms: z.optional(z.int().check(z.positive())),
  check_updates_on_startup: z.optional(z.boolean()),
});

/** Validates an action:progress event payload; returns null when malformed. */
export function parseActionProgress(raw: unknown): ActionProgress | null {
  const parsed = ActionProgressSchema.safeParse(raw);
  return parsed.success ? parsed.data : null;
}

/** Parses one WebSocket text frame; returns null for anything malformed. */
export function parseServerFrame(raw: string): ServerFrame | null {
  let json: unknown;
  try {
    json = JSON.parse(raw);
  } catch {
    return null;
  }
  const parsed = ServerFrameSchema.safeParse(json);
  return parsed.success ? parsed.data : null;
}
