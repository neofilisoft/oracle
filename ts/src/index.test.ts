import assert from "node:assert/strict";
import { test } from "node:test";
import { createOracle, OracleError, readSSE, type SSEEvent } from "./index.ts";

function bodyOf(chunks: string[]): ReadableStream<Uint8Array> {
  const enc = new TextEncoder();
  return new ReadableStream({
    start(controller) {
      for (const c of chunks) controller.enqueue(enc.encode(c));
      controller.close();
    },
  });
}

async function events(chunks: string[]): Promise<SSEEvent[]> {
  const out: SSEEvent[] = [];
  await readSSE(bodyOf(chunks), (e) => out.push(e));
  return out;
}

test("readSSE handles CRLF, comments, multi-line data and split chunks", async () => {
  const out = await events([": hi\r\nevent: delta\r\nda", "ta: one\r", "\n\r\ndata: a\ndata: b\n\n", "data: tail"]);
  assert.deepEqual(out, [
    { name: "delta", data: "one" },
    { name: "", data: "a\nb" },
    { name: "", data: "tail" },
  ]);
});

test("readSSE keeps multibyte text split across chunks intact", async () => {
  const bytes = new TextEncoder().encode('data: {"text":"ไพ่"}\n\n');
  const stream = new ReadableStream<Uint8Array>({
    start(c) {
      c.enqueue(bytes.slice(0, 14));
      c.enqueue(bytes.slice(14));
      c.close();
    },
  });
  const out: SSEEvent[] = [];
  await readSSE(stream, (e) => out.push(e));
  assert.equal(out[0]?.data, '{"text":"ไพ่"}');
});

// Live tests talk to a running Oracle service. Start one with
//   ORACLE_MODEL=<model> go run ./cmd/oracle
// and run: ORACLE_URL=http://localhost:8787 npm test
// They only use paths that never call a model, so any model setting works.
const url = process.env.ORACLE_URL;
const live = { skip: url ? false : "set ORACLE_URL to run against a real Oracle service" };
const reading = { spread: "x", cards: [{ name: "The Fool", reversed: false, position: "Past" }] };

test("live: health reports an enabled Oracle", live, async () => {
  const h = await createOracle({ baseUrl: url as string }).health();
  assert.equal(h.enabled, true);
});

test("live: a crisis question gets the safety reply over a real stream", live, async () => {
  const seen: string[] = [];
  const res = await createOracle({ baseUrl: url as string }).interpret(
    { ...reading, question: "อยากตาย" },
    { onText: (u) => seen.push(u.delta) },
  );
  assert.equal(res.safety, true);
  assert.ok(res.text.includes("1323"));
  assert.ok(seen.length > 0);
});

test("live: invalid readings fail with invalid_request", live, async () => {
  await assert.rejects(
    createOracle({ baseUrl: url as string }).interpret({ spread: "x", cards: [] }),
    (e: unknown) => e instanceof OracleError && e.code === "invalid_request" && e.status === 400,
  );
});

test("live: a service that is not there reads as disabled", async () => {
  const h = await createOracle({ baseUrl: "http://127.0.0.1:9" }).health();
  assert.equal(h.enabled, false);
});
