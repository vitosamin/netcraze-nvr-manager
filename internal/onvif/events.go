package onvif

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"strings"
	"time"
)

type subscription struct {
	Created time.Time
	URL     string
}

type pullMessage struct {
	Topic     string
	DataItems []dataItem
}

type dataItem struct {
	Name  string
	Value string
}

func (c *Client) createPullPoint(ctx context.Context, eventsXAddr string) (subscription, error) {
	body := `<tev:CreatePullPointSubscription><tev:InitialTerminationTime>PT300S</tev:InitialTerminationTime></tev:CreatePullPointSubscription>`
	var r struct {
		SubscriptionReference struct {
			Address string `xml:"Address"`
		} `xml:"SubscriptionReference"`
	}
	if err := c.call(ctx, eventsXAddr, tevNS+"/CreatePullPointSubscription", body, &r); err != nil {
		return subscription{}, err
	}
	addr := NormalizeXAddr(eventsXAddr, r.SubscriptionReference.Address)
	if addr == "" || !ValidDeviceURL(addr) {
		return subscription{}, errors.New("ONVIF: камера не вернула адрес подписки на события")
	}
	return subscription{Created: time.Now(), URL: addr}, nil
}

func (c *Client) pollMessages(ctx context.Context, subURL string, timeout time.Duration) ([]pullMessage, error) {
	if timeout <= 0 {
		timeout = 8 * time.Second
	}
	// The request lasts on the server for timeout seconds; keep a little slack
	// for network and XML processing.
	pollCtx, cancel := context.WithTimeout(ctx, timeout+5*time.Second)
	defer cancel()
	body := fmt.Sprintf(`<tev:PullMessages><tev:Timeout>PT%dS</tev:Timeout><tev:MessageLimit>10</tev:MessageLimit></tev:PullMessages>`, int(timeout.Seconds()))
	var r struct {
		Notifications []struct {
			Topic   string `xml:"Topic"`
			Message struct {
				Inner []byte `xml:",innerxml"`
			} `xml:"Message"`
		} `xml:"NotificationMessage"`
	}
	if err := c.call(pollCtx, subURL, tevNS+"/PullMessages", body, &r); err != nil {
		return nil, err
	}
	out := make([]pullMessage, 0, len(r.Notifications))
	for _, n := range r.Notifications {
		pm := pullMessage{Topic: strings.TrimSpace(n.Topic)}
		dec := xml.NewDecoder(strings.NewReader(string(n.Message.Inner)))
		for {
			tok, err := dec.Token()
			if err != nil {
				break
			}
			se, ok := tok.(xml.StartElement)
			if !ok {
				continue
			}
			if se.Name.Local == "SimpleItem" {
				name, value := "", ""
				for _, a := range se.Attr {
					switch a.Name.Local {
					case "Name":
						name = a.Value
					case "Value":
						value = a.Value
					}
				}
				pm.DataItems = append(pm.DataItems, dataItem{Name: name, Value: value})
			}
		}
		out = append(out, pm)
	}
	return out, nil
}

// parseMotion extracts the motion boolean from a PullPoint notification.
// It accepts common ONVIF topic variants:
//
//	tns1:RuleEngine/CellMotionDetector/Motion (IsMotion)
//	tns1:VideoSource/MotionAlarm (State)
func (m pullMessage) parseMotion() (bool, bool) {
	topic := strings.ToLower(m.Topic)
	looksMotion := strings.Contains(topic, "motion") || strings.Contains(topic, "alarm") ||
		strings.Contains(m.Topic, "MotionAlarm")
	if !looksMotion {
		return false, false
	}
	for _, item := range m.DataItems {
		name := strings.ToLower(item.Name)
		val := strings.ToLower(strings.TrimSpace(item.Value))
		if name != "ismotion" && name != "motion" && name != "state" && name != "logicalstate" &&
			name != "active" && name != "alarm" {
			continue
		}
		switch val {
		case "true", "1", "on", "active":
			return true, true
		case "false", "0", "off", "inactive":
			return false, true
		}
	}
	return false, false
}

// WatchMotion opens a PullPoint subscription and calls onEvent on every such
// notification. onReady is called once the first subscription is active. It
// blocks until ctx is cancelled. If the subscription is lost later, it
// reconnects with a short backoff; the initial failure is returned immediately
// so the caller can mark ONVIF events as unsupported.
func (c *Client) WatchMotion(ctx context.Context, eventsXAddr string, onReady func(), onEvent func(active bool, at time.Time)) error {
	if eventsXAddr == "" {
		return errors.New("камера не сообщила адрес сервиса событий")
	}
	first := true
	for {
		if ctx.Err() != nil {
			return nil
		}
		createCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		sub, err := c.createPullPoint(createCtx, eventsXAddr)
		cancel()
		if err != nil {
			if first {
				return err
			}
			if !sleep(ctx, 3*time.Second) {
				return nil
			}
			continue
		}
		if first {
			first = false
			if onReady != nil {
				onReady()
			}
		}
		for {
			if ctx.Err() != nil {
				return nil
			}
			if time.Since(sub.Created) > 4*time.Minute {
				break
			}
			msgs, err := c.pollMessages(ctx, sub.URL, 8*time.Second)
			if err != nil {
				if ctx.Err() != nil {
					return nil
				}
				break
			}
			for _, msg := range msgs {
				if active, ok := msg.parseMotion(); ok {
					onEvent(active, time.Now())
				}
			}
		}
		if !sleep(ctx, time.Second) {
			return nil
		}
	}
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
