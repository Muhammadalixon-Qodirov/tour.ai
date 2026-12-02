package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// JSON — bitta oqimsiz so'rov, javob JSON obyekt (response_format=json_object). "Aqlli yig'ish" gapni tartibli
// so'rovga aylantirish uchun. Kalitlar navbat bilan, hammasi limitda bo'lsa zaxira model (stream bilan bir xil).
func (g *Groq) JSON(ctx context.Context, system, user string, maxTokens int) (string, error) {
	start := int(g.next.Add(1)-1) % len(g.keys)
	var lastErr error
	for _, m := range []string{g.model, g.backup} {
		if m == "" {
			continue
		}
		for i := range g.keys {
			key := g.keys[(start+i)%len(g.keys)]
			payload := map[string]any{"model": m, "temperature": 0, "max_completion_tokens": maxTokens,
				"response_format": map[string]string{"type": "json_object"},
				"messages":        []oaMessage{{Role: "system", Content: system}, {Role: "user", Content: user}}}
			if strings.HasPrefix(m, "openai/gpt-oss") {
				payload["reasoning_effort"] = "low"
			}
			body, _ := json.Marshal(payload)
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.baseURL+"/chat/completions", bytes.NewReader(body))
			if err != nil {
				return "", err
			}
			req.Header.Set("Authorization", "Bearer "+key)
			req.Header.Set("Content-Type", "application/json")
			res, err := g.hc.Do(req)
			if err != nil {
				lastErr = err
				continue
			}
			b, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
			res.Body.Close()
			if res.StatusCode != http.StatusOK {
				lastErr = fmt.Errorf("groq %d: %.200s", res.StatusCode, b)
				if res.StatusCode == 429 || res.StatusCode == 401 || res.StatusCode == 403 || res.StatusCode >= 500 {
					continue
				}
				return "", lastErr
			}
			var out struct {
				Choices []struct {
					Message struct {
						Content string `json:"content"`
					} `json:"message"`
				} `json:"choices"`
			}
			if err := json.Unmarshal(b, &out); err != nil || len(out.Choices) == 0 {
				return "", fmt.Errorf("groq: javob o'qilmadi")
			}
			return out.Choices[0].Message.Content, nil
		}
	}
	return "", lastErr
}
