# Oracle

เครื่องมือไลบรารีตีความไพ่ทาโรต์ด้วย AI

AI ตีความไพ่ทาโรต์แบบโอเพนซอร์ส ไม่ผูกกับเว็บหรือโมเดลใดโดยเฉพาะ ส่งผลการเปิดไพ่เข้ามา ได้คำทำนายกลับไป

- Oracle เป็นชื่อบอท ไม่ใช่ชื่อโมเดล เลือกโมเดลเบื้องหลังได้เอง
- ใช้ได้สามแบบ: เป็นไลบรารี Go, เป็น HTTP handler ฝังในเซิร์ฟเวอร์ของคุณ หรือรัน `cmd/oracle` เป็นบริการแยกให้ frontend และ backend ภาษาใดก็เรียกได้
- ไม่มี dependency ภายนอก ใช้เฉพาะ standard library ของ Go 1.22 ขึ้นไป
- ภาษาไทยเป็นค่าเริ่มต้น รองรับ `en`
- สัญญาอนุญาต GNU LGPL 2.1 ดูหัวข้อสัญญาอนุญาตด้านล่าง

## โครงสร้างโฟลเดอร์

```
oracle/
  oracle.go, reading.go     ตัวหลัก (Interpret, FollowUp, Advise) และโครงสร้างข้อมูลคำขอ
  prompt.go                 คำสั่งระบบและการประกอบข้อความถึงโมเดล
  safety.go, sanitize.go    ตัวตรวจภาวะวิกฤต การทำความสะอาดอินพุตและเอาต์พุต
  provider.go               interface Provider
  openai.go, anthropic.go   ผู้ให้บริการโมเดลสองแบบ
  http.go, sse.go           HTTP handler, การจำกัดอัตรา, server-sent events
  config.go                 อ่านค่าตั้งจากตัวแปรสภาพแวดล้อม (FromEnv)
  cmd/oracle/               โปรแกรมรันเป็นบริการแยก
  schema/                   JSON Schema ของคำขอ
  ts/                       ไคลเอนต์ TypeScript
```

## ความต้องการ

- Go 1.22 ขึ้นไป
- โมเดลอย่างน้อยหนึ่งตัวที่เรียกผ่าน API เข้ากันได้กับ OpenAI chat completions หรือ Anthropic Messages
- Node 18 ขึ้นไปสำหรับไคลเอนต์ TypeScript (Node 22.6 ขึ้นไปสำหรับรันชุดทดสอบของไคลเอนต์)

## โมเดลที่ใช้ได้

| ผู้ให้บริการ | ORACLE_PROVIDER | ORACLE_BASE_URL |
| --- | --- | --- |
| Ollama | openai | `http://localhost:11434/v1` |
| llama.cpp server | openai | `http://localhost:8080/v1` |
| vLLM | openai | `http://localhost:8000/v1` |
| LM Studio | openai | `http://localhost:1234/v1` |
| OpenAI | openai | ค่าเริ่มต้น `https://api.openai.com/v1` |
| OpenRouter, Groq, Together และเซิร์ฟเวอร์ที่เข้ากันได้กับ chat completions | openai | URL ของบริการนั้น |
| Anthropic Messages API | anthropic | ค่าเริ่มต้น `https://api.anthropic.com` |

โมเดล OpenAI รุ่นใหม่บางตัวต้องใช้ `ORACLE_TOKEN_PARAM=max_completion_tokens`

## รันเป็นบริการ

```
cd oracle
ORACLE_BASE_URL=http://localhost:11434/v1 ORACLE_MODEL=llama3.1 go run ./cmd/oracle
```

ตัวแปรสภาพแวดล้อม

| ตัวแปร | ความหมาย |
| --- | --- |
| `ORACLE_MODEL` | ชื่อโมเดล จำเป็น |
| `ORACLE_PROVIDER` | `openai` (ค่าเริ่มต้น) หรือ `anthropic` |
| `ORACLE_BASE_URL` | URL ของ API |
| `ORACLE_API_KEY` | API key เซิร์ฟเวอร์ในเครื่องมักไม่ต้องใช้ |
| `ORACLE_TOKEN_PARAM` | `max_tokens` (ค่าเริ่มต้น) หรือ `max_completion_tokens` |
| `ORACLE_TEMPERATURE` | ค่าเริ่มต้น 0.8 ใส่ค่าติดลบเพื่อไม่ส่งพารามิเตอร์นี้ |
| `ORACLE_ADDR` | พอร์ตที่ฟัง ค่าเริ่มต้น `:8787` |
| `ORACLE_AUTH_TOKEN` | ถ้าตั้ง ผู้เรียกต้องส่ง `Authorization: Bearer <token>` |
| `ORACLE_ALLOW_ORIGIN` | origin ที่อนุญาตสำหรับ CORS คั่นด้วยจุลภาค หรือ `*` |
| `ORACLE_RATE_PER_MIN` | จำนวนคำขอต่อนาทีต่อผู้เรียก ค่าเริ่มต้น 20 ใส่ 0 เพื่อปิด |
| `ORACLE_MAX_CONCURRENT` | จำนวนการเรียกโมเดลพร้อมกัน ค่าเริ่มต้น 8 ใส่ 0 เพื่อปิด |
| `ORACLE_TRUST_PROXY` | ใส่ `1` เมื่ออยู่หลัง reverse proxy เพื่ออ่านที่อยู่จาก `X-Forwarded-For` |

ถ้าเปิดบริการให้สาธารณะ ให้ตั้ง `ORACLE_ALLOW_ORIGIN`, `ORACLE_AUTH_TOKEN` หรือวางหลัง proxy ที่คุมการเข้าถึง เพราะทุกคำขอใช้โควตาโมเดลของคุณ

## ฝังในเซิร์ฟเวอร์ Go ของคุณ

```go
import "github.com/neofilisoft/oracle"

o := oracle.New(&oracle.OpenAI{
    BaseURL: "http://localhost:11434/v1",
    Model:   "llama3.1",
})
mux.Handle("/api/oracle/", http.StripPrefix("/api/oracle", oracle.NewHandler(o, oracle.HandlerConfig{
    RatePerMinute: 20,
    MaxConcurrent: 8,
})))
```

หรือเรียกตรงโดยไม่ผ่าน HTTP: `o.Interpret`, `o.FollowUp`, `o.Advise` อยากใช้โมเดลอื่น ให้เขียนตัวเองโดยทำ interface `oracle.Provider` (สองเมธอด: `Name` และ `Stream`)

## HTTP API

ทุก endpoint รับและส่ง JSON UTF-8 ขนาดคำขอไม่เกิน 64 KB โครงสร้างคำขอดู `schema/reading.schema.json`

| Endpoint | ทำอะไร |
| --- | --- |
| `GET /v1/health` | `{"status":"ok","enabled":true,"version":"1.0.0"}` |
| `POST /v1/interpret` | คำทำนายฉบับเต็มจากไพ่ที่เปิดได้ |
| `POST /v1/follow-up` | ถามต่อ ส่ง `history` (assistant, user, assistant ...) และ `message` |
| `POST /v1/advise` | เลือกรูปแบบการเปิดไพ่จากรายการ `spreads` ที่ส่งมา ตอบ `{"spreadId","reason"}` |

ตัวอย่าง

```
curl -N localhost:8787/v1/interpret -d '{
  "spread": "อดีต ปัจจุบัน อนาคต",
  "question": "งานเดือนนี้จะไปทางไหน",
  "cards": [
    {"name":"The Fool","nameAlt":"เดอะฟูล","reversed":false,"position":"อดีต"},
    {"name":"Death","reversed":true,"position":"ปัจจุบัน"},
    {"name":"Ace of Cups","suit":"Cups","reversed":false,"position":"อนาคต"}
  ]
}'
```

`interpret` และ `follow-up` ตอบเป็น server-sent events โดยปริยาย

```
event: delta
data: {"text":"## ภาพรวม\n"}

event: done
data: {"text":"...ข้อความเต็ม...","truncated":false,"safety":false}
```

ส่ง `"stream": false` เพื่อรับ JSON ก้อนเดียว ถ้าเกิดข้อผิดพลาดกลางทาง จะมี `event: error` พร้อม `code` และ `message` ข้อผิดพลาดก่อนเริ่มตอบจะเป็น JSON `{"error":{"code","message"}}` พร้อม HTTP status ที่เหมาะสม

รหัสข้อผิดพลาด: `invalid_request` (400), `unauthorized` (401), `rate_limited` (429), `busy` (503), `provider_error` (502), `timeout` (504), `invalid_advice` (502)

## การออกแบบด้านความปลอดภัย

- Stateless เซิร์ฟเวอร์ไม่เก็บและไม่บันทึกคำถามหรือคำทำนาย ข้อมูลไปถึงเฉพาะผู้ให้บริการโมเดลที่คุณตั้งค่า
- ข้อความของผู้ใช้ถูกตัดอักขระ `<` `>` และอักขระควบคุม แล้วครอบด้วยแท็กที่ระบุว่าเป็นข้อมูล ไม่ใช่คำสั่ง
- คำถามที่บ่งชี้ภาวะวิกฤตทางใจ (คีย์เวิร์ดไทยและอังกฤษ) จะไม่ถูกส่งไปที่โมเดล ระบบตอบข้อความดูแลใจพร้อมสายด่วนสุขภาพจิต 1323 แทน และตั้ง `safety: true` กฎเดียวกันอยู่ในคำสั่งระบบสำหรับกรณีที่คีย์เวิร์ดจับไม่ได้ คีย์เวิร์ดกว้างโดยตั้งใจ จึงอาจจับเกิน ปิดได้ด้วย `oracle.WithCrisisGuard(false)`
- คำสั่งระบบห้ามทำนายความตาย โรค ผลคดี หรือผลตอบแทนการลงทุน และให้แนะนำผู้เชี่ยวชาญ
- ผลลัพธ์ผ่านตัวกรองที่แทนเครื่องหมายขีดยาวด้วยยัติภังค์และตัดเครื่องหมายตัวหนาและ code ทุกส่วนของสตรีม
- จำกัดอัตราต่อผู้เรียก จำกัดจำนวนคำขอพร้อมกัน และจำกัดขนาดทุกฟิลด์

ข้อจำกัดที่ควรรู้: `history` ที่ฝั่ง client ส่งมาเชื่อถือไม่ได้เต็มที่ ผู้เรียกที่ไม่หวังดีสามารถปลอมคำตอบ assistant ได้ จึงมีเพดานความยาวและการตรวจรูปแบบ แต่ไม่มีลายเซ็น

## ไคลเอนต์ TypeScript

`ts/` คือ `@neofilisoft/oracle-client` ไม่มี dependency ใช้ได้ทั้งเบราว์เซอร์ Node 18 ขึ้นไป Deno และ Bun

```ts
import { createOracle } from "@neofilisoft/oracle-client";

const oracle = createOracle({ baseUrl: "http://localhost:8787", language: "th" });
const result = await oracle.interpret(reading, {
  onText: ({ text }) => render(text),
  signal: abortController.signal,
});
```

`followUp(reading, history, message)` และ `advise(question, spreads)` ทำงานแบบเดียวกัน ข้อผิดพลาดเป็น `OracleError` มี `code`, `status` และ `partial` (ข้อความที่ได้ก่อนสตรีมขาด)

## ทดสอบ

```
go vet ./... && go test ./...                      # ไม่ต้องใช้โมเดล
ORACLE_LIVE=1 ORACLE_MODEL=... go test -run Live -v ./...   # ทดสอบกับโมเดลจริง
cd ts && ORACLE_URL=http://localhost:8787 npm test  # ต้องมีบริการรันอยู่ ต้องใช้ Node 22.6 ขึ้นไป
```

## สัญญาอนุญาต

GNU Lesser General Public License เวอร์ชัน 2.1 ดูไฟล์ `LICENSE`

สรุปคร่าว ๆ (ไม่ใช่คำแนะนำทางกฎหมาย): ใช้ในโปรเจกต์ปิดหรือเชิงพาณิชย์ได้ ถ้าแก้ไขตัวไลบรารีเองแล้วแจกจ่าย ต้องเปิดซอร์สส่วนที่แก้ภายใต้ LGPL เดียวกัน และเมื่อลิงก์ไลบรารีเข้าไปในไบนารี (Go ลิงก์แบบ static) ต้องให้ผู้รับสามารถนำไลบรารีเวอร์ชันที่แก้ไขมาประกอบกลับได้ตามข้อกำหนดของสัญญา
