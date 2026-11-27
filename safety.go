package oracle

import "strings"

var crisisTerms = []string{
	// Thai
	"ฆ่าตัวตาย", "อยากตาย", "ไม่อยากมีชีวิต", "ไม่อยากอยู่ต่อ", "ทำร้ายตัวเอง",
	"จบชีวิต", "ปลิดชีวิต", "กรีดข้อมือ", "ไม่อยากอยู่แล้ว",
	// English
	"suicide", "suicidal", "kill myself", "end my life", "want to die",
	"self-harm", "self harm", "hurt myself", "better off dead",
}

// CrisisCheck reports whether any of the texts signals that the person may be
// in emotional crisis. It is a deliberately broad keyword guard that runs
// before the model is called; the system prompt carries the same rule for
// cases the keywords miss.
func CrisisCheck(texts ...string) bool {
	for _, t := range texts {
		low := strings.ToLower(t)
		for _, term := range crisisTerms {
			if strings.Contains(low, term) {
				return true
			}
		}
	}
	return false
}

// CrisisReply is the fixed message returned instead of a reading.
func CrisisReply(lang string) string {
	if lang == "en" {
		return "I am setting the cards aside for now. What you wrote sounds heavy, and it matters more than any reading.\n\n" +
			"If you are thinking about hurting yourself, please tell someone you trust who is near you right now, or contact your local emergency number or a crisis line in your country. In Thailand the Department of Mental Health hotline is 1323, open 24 hours.\n\n" +
			"If you feel ready, tell me what has been happening. I am here to listen, and we can come back to the cards whenever you like."
	}
	return "ขอวางไพ่ไว้ก่อนนะ สิ่งที่คุณเขียนมาฟังดูหนักมาก และสำคัญกว่าคำทำนายใด ๆ\n\n" +
		"ถ้าตอนนี้คุณกำลังคิดทำร้ายตัวเอง โปรดบอกคนที่ไว้ใจและอยู่ใกล้คุณทันที หรือโทรสายด่วนสุขภาพจิต 1323 ซึ่งเปิดตลอด 24 ชั่วโมง ถ้าอยู่ในอันตรายเฉพาะหน้า โทร 1669\n\n" +
		"ถ้าพร้อมจะเล่า บอกได้เลยว่าช่วงนี้เกิดอะไรขึ้น ฉันพร้อมรับฟัง และเรากลับมาดูไพ่กันได้เมื่อคุณอยากทำ"
}
