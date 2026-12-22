package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Event represents a Docker Engine event from /events.
type Event struct {
	Type      string
	Action    string
	ActorID   string
	ActorName string
	Time      time.Time
}

type apiEvent struct {
	Type   string `json:"Type"`
	Action string `json:"Action"`
	Actor  struct {
		ID         string            `json:"ID"`
		Attributes map[string]string `json:"Attributes"`
	} `json:"Actor"`
	Time     int64 `json:"time"`
	TimeNano int64 `json:"timeNano"`
}

// StreamEvents subscribes to Docker's /events NDJSON stream and emits
// container, network, volume, and image events until ctx is cancelled or the
// daemon closes the connection.
func (c *Client) StreamEvents(ctx context.Context, out chan<- Event) error {
	resp, err := c.doRequestResp(ctx, http.MethodGet, "/events", nil)
	if err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { _ = resp.Body.Close() })
	defer stop()
	defer resp.Body.Close()

	dec := json.NewDecoder(resp.Body)
	for {
		var raw apiEvent
		if err := dec.Decode(&raw); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err == io.EOF {
				return nil
			}
			return fmt.Errorf("docker: events stream: %w", err)
		}
		switch raw.Type {
		case "container", "network", "volume", "image":
		default:
			continue
		}
		var ts time.Time
		if raw.TimeNano > 0 {
			ts = time.Unix(0, raw.TimeNano)
		} else if raw.Time > 0 {
			ts = time.Unix(raw.Time, 0)
		}
		ev := Event{
			Type:      raw.Type,
			Action:    raw.Action,
			ActorID:   raw.Actor.ID,
			ActorName: raw.Actor.Attributes["name"],
			Time:      ts,
		}
		select {
		case out <- ev:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
