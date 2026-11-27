package oracle

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Limits applied to every request, whatever transport delivered it.
const (
	MaxCards         = 12
	MaxQuestionRunes = 400
	MaxNameRunes     = 80
	MaxSpreadRunes   = 120
	MaxPositionRunes = 80
	MaxGuideRunes    = 200
	MaxKeywords      = 8
	MaxKeywordRunes  = 40
	MaxMeaningRunes  = 600
	MaxHistoryTurns  = 12
	MaxTurnRunes     = 6000
	MaxSpreadOptions = 40
)

// Card is one drawn card. Only Name and Position are required.
type Card struct {
	Name          string   `json:"name"`
	NameAlt       string   `json:"nameAlt,omitempty"`
	Suit          string   `json:"suit,omitempty"`
	Reversed      bool     `json:"reversed"`
	Position      string   `json:"position"`
	PositionGuide string   `json:"positionGuide,omitempty"`
	Keywords      []string `json:"keywords,omitempty"`
	Meaning       string   `json:"meaning,omitempty"`
}

// Reading is a finished card draw that the caller wants interpreted.
type Reading struct {
	Spread   string `json:"spread"`
	Question string `json:"question,omitempty"`
	Cards    []Card `json:"cards"`
}

// Turn is one message of a follow-up conversation.
type Turn struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// SpreadOption is a spread the caller offers when asking Oracle to choose one.
type SpreadOption struct {
	ID    string `json:"id"`
	Group string `json:"group,omitempty"`
	Label string `json:"label"`
}

// Clean removes control characters and angle brackets and caps the length.
// Angle brackets are dropped so user text can never close the tags that fence
// it inside a prompt.
func Clean(s string, maxRunes int) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		if r == '<' || r == '>' {
			continue
		}
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			continue
		}
		if r == '\t' {
			r = ' '
		}
		if n >= maxRunes {
			break
		}
		b.WriteRune(r)
		n++
	}
	return strings.TrimSpace(b.String())
}

// Normalize returns a cleaned copy of the reading and reports the first
// problem it finds.
func (r Reading) Normalize() (Reading, error) {
	out := Reading{
		Spread:   Clean(r.Spread, MaxSpreadRunes),
		Question: Clean(r.Question, MaxQuestionRunes),
	}
	if out.Spread == "" {
		return out, invalid("spread is required")
	}
	if len(r.Cards) == 0 {
		return out, invalid("cards must not be empty")
	}
	if len(r.Cards) > MaxCards {
		return out, invalid(fmt.Sprintf("at most %d cards are allowed", MaxCards))
	}
	for i, c := range r.Cards {
		nc := Card{
			Name:          Clean(c.Name, MaxNameRunes),
			NameAlt:       Clean(c.NameAlt, MaxNameRunes),
			Suit:          Clean(c.Suit, MaxNameRunes),
			Reversed:      c.Reversed,
			Position:      Clean(c.Position, MaxPositionRunes),
			PositionGuide: Clean(c.PositionGuide, MaxGuideRunes),
			Meaning:       Clean(c.Meaning, MaxMeaningRunes),
		}
		if nc.Name == "" || nc.Position == "" {
			return out, invalid(fmt.Sprintf("card %d needs name and position", i+1))
		}
		for j, k := range c.Keywords {
			if j >= MaxKeywords {
				break
			}
			if k = Clean(k, MaxKeywordRunes); k != "" {
				nc.Keywords = append(nc.Keywords, k)
			}
		}
		out.Cards = append(out.Cards, nc)
	}
	return out, nil
}

// NormalizeHistory checks that the turns alternate starting with the
// assistant's first reading and end with an assistant turn.
func NormalizeHistory(turns []Turn) ([]Turn, error) {
	if len(turns) == 0 {
		return nil, invalid("history must contain the first reading")
	}
	if len(turns) > MaxHistoryTurns {
		return nil, invalid(fmt.Sprintf("history is limited to %d turns", MaxHistoryTurns))
	}
	out := make([]Turn, 0, len(turns))
	for i, t := range turns {
		want := "assistant"
		if i%2 == 1 {
			want = "user"
		}
		if t.Role != want {
			return nil, invalid("history must alternate assistant, user, assistant and start with assistant")
		}
		content := strings.TrimSpace(t.Content)
		if content == "" || !utf8.ValidString(content) {
			return nil, invalid("history turns must be non-empty text")
		}
		if t.Role == "user" {
			content = Clean(content, MaxTurnRunes)
		} else {
			content = Sanitize(truncateRunes(content, MaxTurnRunes))
		}
		out = append(out, Turn{Role: t.Role, Content: content})
	}
	if out[len(out)-1].Role != "assistant" {
		return nil, invalid("history must end with an assistant turn")
	}
	return out, nil
}

// NormalizeSpreads cleans the list of spreads offered to Advise.
func NormalizeSpreads(in []SpreadOption) ([]SpreadOption, error) {
	if len(in) < 2 {
		return nil, invalid("spreads must list at least two options")
	}
	if len(in) > MaxSpreadOptions {
		return nil, invalid(fmt.Sprintf("at most %d spreads are allowed", MaxSpreadOptions))
	}
	seen := make(map[string]bool, len(in))
	out := make([]SpreadOption, 0, len(in))
	for _, s := range in {
		o := SpreadOption{
			ID:    Clean(s.ID, 60),
			Group: Clean(s.Group, 60),
			Label: Clean(s.Label, MaxSpreadRunes),
		}
		if o.ID == "" || o.Label == "" {
			return nil, invalid("every spread needs id and label")
		}
		if seen[o.ID] {
			return nil, invalid("spread ids must be unique")
		}
		seen[o.ID] = true
		out = append(out, o)
	}
	return out, nil
}

func truncateRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max])
}
