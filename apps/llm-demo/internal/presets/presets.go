// Package presets holds the demo's ready-made tasks. Each one pairs a
// system prompt and a sample input with the JSON Schema the reply must
// match, and shows off a different thing constrained decoding is good for:
// creative content in a fixed shape, extraction from messy text,
// classification with fixed labels, and nested lists with numeric ranges.
package presets

import (
	"encoding/json"
	"fmt"
)

// Preset is one demo task.
type Preset struct {
	ID     string          `json:"id"`
	Title  string          `json:"title"`
	Emoji  string          `json:"emoji"`
	Blurb  string          `json:"blurb"`
	System string          `json:"-"`
	Input  string          `json:"input"`
	Schema json.RawMessage `json:"schema"`
}

// All returns the presets in display order.
func All() []Preset { return all }

// Get returns the preset with the given id.
func Get(id string) (Preset, bool) {
	for _, p := range all {
		if p.ID == id {
			return p, true
		}
	}
	return Preset{}, false
}

// CustomSystem is the system prompt for a schema the user wrote.
const CustomSystem = "You produce JSON that matches the schema you are given. " +
	"Fill every field with content that fits the user's request. Use the " +
	"field names and descriptions as instructions."

func init() {
	for _, p := range all {
		var v map[string]any
		if err := json.Unmarshal(p.Schema, &v); err != nil {
			panic(fmt.Sprintf("preset %s: bad schema: %v", p.ID, err))
		}
	}
}

var all = []Preset{
	{
		ID:    "quest",
		Title: "Quest generator",
		Emoji: "🗺️",
		Blurb: "Creative writing in a shape a game engine can load: enums, number ranges and a list of steps.",
		System: "You are a game writer. Write one short, original side quest for the setting the " +
			"user describes. Keep every text field brief and concrete. Each step happens at a " +
			"named place in that setting.",
		Input: "A foggy fishing village on a cliff, where the lighthouse keeper has gone missing.",
		Schema: json.RawMessage(`{
  "type": "object",
  "additionalProperties": false,
  "required": ["title", "emoji", "difficulty", "giver", "hook", "steps", "reward"],
  "properties": {
    "title": {"type": "string", "maxLength": 60},
    "emoji": {"type": "string", "description": "one emoji for the quest"},
    "difficulty": {"enum": ["easy", "medium", "hard"]},
    "giver": {
      "type": "object",
      "additionalProperties": false,
      "required": ["name", "emoji", "role"],
      "properties": {
        "name": {"type": "string"},
        "emoji": {"type": "string"},
        "role": {"type": "string"}
      }
    },
    "hook": {"type": "string", "description": "two sentences that make the player care", "maxLength": 300},
    "steps": {
      "type": "array", "minItems": 3, "maxItems": 5,
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["place", "goal"],
        "properties": {
          "place": {"type": "string"},
          "goal": {"type": "string", "maxLength": 140}
        }
      }
    },
    "reward": {
      "type": "object",
      "additionalProperties": false,
      "required": ["item", "emoji", "gold"],
      "properties": {
        "item": {"type": "string"},
        "emoji": {"type": "string"},
        "gold": {"type": "integer", "minimum": 0, "maximum": 500}
      }
    }
  }
}`),
	},
	{
		ID:    "character",
		Title: "Character card",
		Emoji: "🧙",
		Blurb: "A stat block with integer stats from 1 to 10 and a role picked from a fixed list.",
		System: "You design characters for a tabletop game. Create one original character from the " +
			"user's idea. Stats go from 1 (weak) to 10 (legendary) and should fit the character.",
		Input: "A retired pirate who now runs a tea shop and secretly still keeps a cannon in the basement.",
		Schema: json.RawMessage(`{
  "type": "object",
  "additionalProperties": false,
  "required": ["name", "emoji", "role", "age", "traits", "stats", "catchphrase", "secret"],
  "properties": {
    "name": {"type": "string"},
    "emoji": {"type": "string"},
    "role": {"enum": ["fighter", "rogue", "mage", "healer", "bard", "merchant"]},
    "age": {"type": "integer", "minimum": 1, "maximum": 999},
    "traits": {"type": "array", "minItems": 3, "maxItems": 3, "items": {"type": "string", "maxLength": 30}},
    "stats": {
      "type": "object",
      "additionalProperties": false,
      "required": ["strength", "agility", "wits", "charm"],
      "properties": {
        "strength": {"type": "integer", "minimum": 1, "maximum": 10},
        "agility": {"type": "integer", "minimum": 1, "maximum": 10},
        "wits": {"type": "integer", "minimum": 1, "maximum": 10},
        "charm": {"type": "integer", "minimum": 1, "maximum": 10}
      }
    },
    "catchphrase": {"type": "string", "maxLength": 120},
    "secret": {"type": "string", "maxLength": 200}
  }
}`),
	},
	{
		ID:    "extract",
		Title: "Event extraction",
		Emoji: "📅",
		Blurb: "Pull clean records out of a messy message: ISO dates by regex pattern, null when a field is missing.",
		System: "Extract every event from the user's text. Today is 2026-11-29 (a Sunday); turn " +
			"relative dates into YYYY-MM-DD. Use 24-hour HH:MM times. If the text doesn't say a " +
			"time or a place, use null; never invent one.",
		Input: "hey all! book club moves to thursday this week, 7pm at Ania's place. " +
			"also don't forget the climbing trip next saturday, we leave from the train station at 8:30. " +
			"and dinner for Marek's birthday on the 12th of december, place TBD",
		Schema: json.RawMessage(`{
  "type": "object",
  "additionalProperties": false,
  "required": ["events"],
  "properties": {
    "events": {
      "type": "array", "maxItems": 10,
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["title", "emoji", "date", "time", "place"],
        "properties": {
          "title": {"type": "string", "maxLength": 60},
          "emoji": {"type": "string"},
          "date": {"type": "string", "pattern": "^\\d{4}-\\d{2}-\\d{2}$"},
          "time": {"type": ["string", "null"], "pattern": "^\\d{2}:\\d{2}$"},
          "place": {"type": ["string", "null"]}
        }
      }
    }
  }
}`),
	},
	{
		ID:    "triage",
		Title: "Review triage",
		Emoji: "🏷️",
		Blurb: "Classification: every review gets a sentiment from a fixed list, a 1–5 score, topics and a draft reply.",
		System: "You triage customer reviews for a small board-game café. For each review, in order, " +
			"give its sentiment, a score from 1 to 5, its topics from the allowed list, and a short, " +
			"friendly reply from the owner.",
		Input: "1. Best hot chocolate in town and the staff taught us Catan in 5 minutes!\n" +
			"2. Waited 40 minutes for a table even though we booked. Games were fun though.\n" +
			"3. Half the pieces were missing from the game we picked. Not coming back.\n" +
			"4. ok place, a bit loud on friday evenings",
		Schema: json.RawMessage(`{
  "type": "object",
  "additionalProperties": false,
  "required": ["reviews", "summary"],
  "properties": {
    "reviews": {
      "type": "array", "minItems": 1, "maxItems": 10,
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["number", "sentiment", "score", "topics", "reply"],
        "properties": {
          "number": {"type": "integer", "minimum": 1},
          "sentiment": {"enum": ["positive", "mixed", "negative"]},
          "score": {"type": "integer", "minimum": 1, "maximum": 5},
          "topics": {
            "type": "array", "minItems": 1, "maxItems": 3,
            "items": {"enum": ["food", "drinks", "staff", "games", "waiting", "noise", "price", "booking"]}
          },
          "reply": {"type": "string", "maxLength": 200}
        }
      }
    },
    "summary": {"type": "string", "description": "one sentence for the owner", "maxLength": 200}
  }
}`),
	},
	{
		ID:    "recipe",
		Title: "Fridge recipe",
		Emoji: "🍳",
		Blurb: "Nested lists with quantities and a time budget, from whatever is in the fridge.",
		System: "You are a practical home cook. Suggest one recipe that uses mostly what the user " +
			"has. You may assume salt, pepper, oil and water. Keep the steps short.",
		Input: "3 eggs, half a leek, some cheddar, two cold boiled potatoes, a lemon",
		Schema: json.RawMessage(`{
  "type": "object",
  "additionalProperties": false,
  "required": ["name", "emoji", "minutes", "servings", "ingredients", "steps"],
  "properties": {
    "name": {"type": "string", "maxLength": 60},
    "emoji": {"type": "string"},
    "minutes": {"type": "integer", "minimum": 5, "maximum": 120},
    "servings": {"type": "integer", "minimum": 1, "maximum": 6},
    "ingredients": {
      "type": "array", "minItems": 2, "maxItems": 12,
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["item", "amount"],
        "properties": {
          "item": {"type": "string"},
          "amount": {"type": "string", "maxLength": 30}
        }
      }
    },
    "steps": {"type": "array", "minItems": 2, "maxItems": 8, "items": {"type": "string", "maxLength": 200}}
  }
}`),
	},
}
