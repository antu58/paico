package main

import (
	"encoding/json"
	"strings"

	"golang.org/x/net/html"
)

// A timeline describes public numbers and references, never executable
// content. Only the separate, authorized page can run its own scripts.
type mediaTimeline struct {
	Unit    string `json:"unit"`
	Initial int    `json:"initial"`
	Points  []struct {
		Minute *int     `json:"minute"`
		Value  *float64 `json:"value"`
		Label  string   `json:"label,omitempty"`
		Image  string   `json:"image,omitempty"`
	} `json:"points"`
}

func parseTimeline(body string) *mediaTimeline {
	if !strings.Contains(body, "paico-timeline") {
		return nil
	}
	z := html.NewTokenizer(strings.NewReader(body))
	var timeline *mediaTimeline
	for {
		switch z.Next() {
		case html.ErrorToken:
			return timeline
		case html.StartTagToken:
			tag := z.Token()
			if tag.Data != "script" {
				continue
			}
			var id, kind string
			for _, attr := range tag.Attr {
				switch attr.Key {
				case "id":
					id = attr.Val
				case "type":
					kind = attr.Val
				}
			}
			if id != "paico-timeline" {
				continue
			}
			require(timeline == nil && kind == "application/json" && z.Next() == html.TextToken, 400, "invalid timeline declaration")
			timeline = new(mediaTimeline)
			require(json.Unmarshal(z.Text(), timeline) == nil && len(timeline.Points) > 1 && strings.TrimSpace(timeline.Unit) != "", 400, "invalid timeline")
			last := -1
			for _, p := range timeline.Points {
				require(p.Minute != nil && p.Value != nil && *p.Minute > last && *p.Minute < 24*60, 400, "invalid timeline point")
				last = *p.Minute
			}
			require(timeline.Initial >= *timeline.Points[0].Minute && timeline.Initial <= last, 400, "invalid timeline initial minute")
		}
	}
}

func (series *mediaTimeline) checkFrames(cards []resourceCard) {
	images := map[string]bool{}
	for _, c := range cards {
		for _, item := range c.Items {
			if item.Preview == "image" && item.Status != "cleared" {
				images[item.ID] = true
			}
		}
	}
	for i, p := range series.Points {
		if p.Image != "" || i == 0 || i == len(series.Points)-1 {
			require(images[p.Image], 403, "timeline requires this turn's image references")
		}
	}
}
