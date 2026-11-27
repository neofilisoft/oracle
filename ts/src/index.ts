/**
 * Client for the Oracle tarot interpretation service.
 *
 * It has no dependencies and works in browsers, Node 18+, Deno and Bun. It
 * only needs `fetch`, so any frontend or backend can use it.
 */

export type OracleLanguage = "th" | "en";

export interface OracleCard {
  name: string;
  nameAlt?: string;
  suit?: string;
  reversed: boolean;
  position: string;
  positionGuide?: string;
  keywords?: string[];
  meaning?: string;
}

export interface OracleReading {
  spread: string;
  question?: string;
  cards: OracleCard[];
}

export interface OracleTurn {
  role: "user" | "assistant";
  content: string;
}

export interface OracleSpreadOption {
  id: string;
  group?: string;
  label: string;
}

export interface OracleResult {
  text: string;
  truncated: boolean;
  /** True when the crisis guard answered instead of a reading. */
  safety: boolean;
}

export interface OracleAdvice {
  spreadId: string;
  reason: string;
}

export interface OracleHealth {
  enabled: boolean;
  version?: string;
  languages?: string[];
}

export interface CallOptions {
  signal?: AbortSignal;
  onText?: (update: { text: string; delta: string }) => void;
}

export interface OracleConfig {
  /** Base URL of the service, for example "https://oracle.example.com" or "api/oracle". */
  baseUrl: string;
  language?: OracleLanguage;
  /** Sent as "Authorization: Bearer <token>" when the service requires one. */
  token?: string;
  fetch?: typeof fetch;
}

export interface OracleClient {
  health(signal?: AbortSignal): Promise<OracleHealth>;
  interpret(reading: OracleReading, options?: CallOptions): Promise<OracleResult>;
  followUp(reading: OracleReading, history: OracleTurn[], message: string, options?: CallOptions): Promise<OracleResult>;
  advise(question: string, spreads: OracleSpreadOption[], options?: CallOptions): Promise<OracleAdvice>;
}

export class OracleError extends Error {
  readonly code: string;
  readonly status: number;
  /** Text received before the stream failed, if any. */
  readonly partial: string;

  constructor(code: string, message: string, status = 0, partial = "") {
    super(message);
    this.name = "OracleError";
    this.code = code;
    this.status = status;
    this.partial = partial;
  }
}

export interface SSEEvent {
  name: string;
  data: string;
}

/** Parses a text/event-stream body and calls onEvent for every event. */
export async function readSSE(body: ReadableStream<Uint8Array>, onEvent: (event: SSEEvent) => void): Promise<void> {
  const reader = body.getReader();
  const decoder = new TextDecoder();
  let buffer = "";
  let name = "";
  let data: string[] = [];

  const dispatch = (): void => {
    if (name === "" && data.length === 0) return;
    const event = { name, data: data.join("\n") };
    name = "";
    data = [];
    onEvent(event);
  };

  const line = (raw: string): void => {
    if (raw === "") return dispatch();
    if (raw.startsWith(":")) return;
    const at = raw.indexOf(":");
    const field = at < 0 ? raw : raw.slice(0, at);
    let value = at < 0 ? "" : raw.slice(at + 1);
    if (value.startsWith(" ")) value = value.slice(1);
    if (field === "event") name = value;
    else if (field === "data") data.push(value);
  };

  for (;;) {
    const { value, done } = await reader.read();
    buffer += decoder.decode(value, { stream: !done });
    for (;;) {
      const m = /\r\n|\n|\r/.exec(buffer);
      // A trailing CR may be the first half of a CRLF split across chunks.
      if (!m || (m[0] === "\r" && m.index === buffer.length - 1 && !done)) break;
      line(buffer.slice(0, m.index));
      buffer = buffer.slice(m.index + m[0].length);
    }
    if (done) break;
  }
  if (buffer !== "") line(buffer);
  dispatch();
}

function join(base: string, path: string): string {
  return `${base.replace(/\/+$/, "")}${path}`;
}

async function failure(res: Response): Promise<OracleError> {
  let code = "http_error";
  let message = `Oracle returned ${res.status}`;
  try {
    const body = (await res.json()) as { error?: { code?: string; message?: string } };
    if (body.error?.code) code = body.error.code;
    if (body.error?.message) message = body.error.message;
  } catch {
    /* body was not JSON */
  }
  return new OracleError(code, message, res.status);
}

export function createOracle(config: OracleConfig): OracleClient {
  const doFetch = config.fetch ?? ((input, init) => fetch(input, init));
  const language = config.language ?? "th";

  const headers = (): Record<string, string> => {
    const h: Record<string, string> = { "Content-Type": "application/json" };
    if (config.token) h.Authorization = `Bearer ${config.token}`;
    return h;
  };

  const send = async (path: string, body: unknown, signal?: AbortSignal): Promise<Response> => {
    try {
      return await doFetch(join(config.baseUrl, path), {
        method: "POST",
        headers: headers(),
        body: JSON.stringify(body),
        signal,
      });
    } catch (e) {
      if (signal?.aborted || (e instanceof DOMException && e.name === "AbortError")) {
        throw new OracleError("cancelled", "request cancelled");
      }
      throw new OracleError("network_error", "could not reach Oracle");
    }
  };

  const stream = async (path: string, body: Record<string, unknown>, options: CallOptions = {}): Promise<OracleResult> => {
    const res = await send(path, { ...body, language, stream: true }, options.signal);
    if (!res.ok) throw await failure(res);
    if (!res.body) throw new OracleError("network_error", "Oracle sent no body", res.status);

    let text = "";
    let result: OracleResult | null = null;
    let streamError: OracleError | null = null;
    try {
      await readSSE(res.body, (ev) => {
        const payload = JSON.parse(ev.data) as Record<string, unknown>;
        if (ev.name === "delta" && typeof payload.text === "string") {
          text += payload.text;
          options.onText?.({ text, delta: payload.text });
        } else if (ev.name === "done") {
          result = {
            text: typeof payload.text === "string" ? payload.text : text,
            truncated: payload.truncated === true,
            safety: payload.safety === true,
          };
        } else if (ev.name === "error") {
          streamError = new OracleError(String(payload.code ?? "provider_error"), String(payload.message ?? "stream failed"), res.status, text);
        }
      });
    } catch (e) {
      if (options.signal?.aborted) throw new OracleError("cancelled", "request cancelled", 0, text);
      throw new OracleError("network_error", "the connection to Oracle was interrupted", res.status, text);
    }
    if (streamError) throw streamError;
    if (!result) throw new OracleError("network_error", "the answer ended early", res.status, text);
    return result;
  };

  return {
    async health(signal) {
      try {
        const res = await doFetch(join(config.baseUrl, "/v1/health"), { signal, headers: config.token ? { Authorization: `Bearer ${config.token}` } : undefined });
        if (!res.ok || !(res.headers.get("content-type") ?? "").includes("application/json")) return { enabled: false };
        const body = (await res.json()) as { status?: string; enabled?: boolean; version?: string; languages?: string[] };
        return { enabled: body.status === "ok" && body.enabled === true, version: body.version, languages: body.languages };
      } catch {
        return { enabled: false };
      }
    },

    interpret(reading, options) {
      return stream("/v1/interpret", { ...reading }, options);
    },

    followUp(reading, history, message, options) {
      return stream("/v1/follow-up", { ...reading, history, message }, options);
    },

    async advise(question, spreads, options = {}) {
      const res = await send("/v1/advise", { question, spreads, language }, options.signal);
      if (!res.ok) throw await failure(res);
      const body = (await res.json()) as Partial<OracleAdvice>;
      if (typeof body.spreadId !== "string") throw new OracleError("invalid_advice", "Oracle returned no spread", res.status);
      return { spreadId: body.spreadId, reason: typeof body.reason === "string" ? body.reason : "" };
    },
  };
}
