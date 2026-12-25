// SPDX-License-Identifier: AGPL-3.0-only

package convert

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
)

type sourceNotificationXML struct {
	XMLName xml.Name         `xml:"NotificationConfiguration"`
	XMLNS   string           `xml:"xmlns,attr,omitempty"`
	Queues  []sourceQueueXML `xml:"QueueConfiguration"`
}

type sourceQueueXML struct {
	ID     string                    `xml:"Id,omitempty"`
	Queue  string                    `xml:"Queue"`
	Events []string                  `xml:"Event"`
	Filter *sourceNotificationFilter `xml:"Filter,omitempty"`
}

type sourceNotificationFilter struct {
	S3Key *sourceS3KeyXML `xml:"S3Key,omitempty"`
}

type sourceS3KeyXML struct {
	Rules []sourceFilterRuleXML `xml:"FilterRule"`
}

type sourceFilterRuleXML struct {
	Name  string `xml:"Name"`
	Value string `xml:"Value"`
}

// convertNotificationXML parses a stored notification configuration strictly,
// maps only the explicit MinIO Webhook queue ARN namespace to OpenStor, and
// re-encodes canonical XML.
func convertNotificationXML(data []byte) ([]byte, []string, error) {
	parsed, err := parseSourceNotificationXML(data)
	if err != nil {
		return nil, nil, fmt.Errorf("notification XML: %w", err)
	}
	var ids []string
	out := sourceNotificationXML{XMLNS: parsed.XMLNS}
	if out.XMLNS == "" {
		out.XMLNS = "http://s3.amazonaws.com/doc/2006-03-01/"
	}
	for _, q := range parsed.Queues {
		if q.Queue == "" {
			return nil, nil, errors.New("notification XML: empty queue ARN")
		}
		mapped, id, err := mapSourceWebhookARN(q.Queue)
		if err != nil {
			return nil, nil, err
		}
		q.Queue = mapped
		ids = append(ids, id)
		out.Queues = append(out.Queues, q)
	}
	if len(out.Queues) == 0 {
		return nil, nil, errors.New("notification XML: empty queue configuration")
	}
	dataOut, err := xml.Marshal(out)
	if err != nil {
		return nil, nil, err
	}
	if err := validateTargetNotificationXML(dataOut); err != nil {
		return nil, nil, err
	}
	return dataOut, ids, nil
}

func parseSourceNotificationXML(data []byte) (sourceNotificationXML, error) {
	var out sourceNotificationXML
	if err := decodeStrictNotificationXML(data, &out); err != nil {
		return out, err
	}
	if len(out.Queues) == 0 {
		return out, errors.New("empty queue configuration")
	}
	seenConfig := make(map[string]struct{})
	for i := range out.Queues {
		q := &out.Queues[i]
		if q.Queue == "" {
			return out, fmt.Errorf("queue %d has empty Queue", i)
		}
		if len(q.Events) == 0 {
			return out, fmt.Errorf("queue %d has no Event", i)
		}
		if q.Filter != nil && q.Filter.S3Key != nil {
			seenNames := make(map[string]struct{})
			for _, rule := range q.Filter.S3Key.Rules {
				if rule.Name != "prefix" && rule.Name != "suffix" {
					return out, fmt.Errorf("queue %d invalid filter name %q", i, rule.Name)
				}
				if _, dup := seenNames[rule.Name]; dup {
					return out, fmt.Errorf("queue %d duplicate filter name %q", i, rule.Name)
				}
				seenNames[rule.Name] = struct{}{}
				for _, seg := range strings.Split(rule.Value, "/") {
					if seg == "." || seg == ".." {
						return out, fmt.Errorf("queue %d invalid filter value %q", i, rule.Value)
					}
				}
				if len(rule.Value) > 1024 || strings.Contains(rule.Value, `\`) {
					return out, fmt.Errorf("queue %d invalid filter value %q", i, rule.Value)
				}
			}
		}
		cfgKey := q.ID + "|" + q.Queue
		if _, dup := seenConfig[cfgKey]; dup {
			return out, fmt.Errorf("duplicate queue configuration %q", cfgKey)
		}
		seenConfig[cfgKey] = struct{}{}
	}
	return out, nil
}

func decodeStrictNotificationXML(data []byte, out *sourceNotificationXML) error {
	dec := xml.NewDecoder(bytes.NewReader(data))
	stack := make([]string, 0, 8)
	textParent := func() string {
		if len(stack) == 0 {
			return ""
		}
		return stack[len(stack)-1]
	}
	root := true
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		start, ok := tok.(xml.StartElement)
		if !ok {
			if _, ok := tok.(xml.EndElement); ok {
				if len(stack) == 0 {
					return errors.New("unexpected closing element")
				}
				stack = stack[:len(stack)-1]
				continue
			}
			if cd, ok := tok.(xml.CharData); ok && len(bytes.TrimSpace(cd)) != 0 {
				switch textParent() {
				case "Id", "Queue", "Event", "Name", "Value":
				default:
					return errors.New("unexpected character data")
				}
			}
			continue
		}
		name := start.Name.Local
		if root {
			if name != "NotificationConfiguration" {
				return fmt.Errorf("unexpected root <%s>", name)
			}
			for _, attr := range start.Attr {
				if attr.Name.Local != "xmlns" && attr.Name.Space != "xmlns" {
					return fmt.Errorf("unsupported attribute %q", attr.Name.Local)
				}
			}
			stack = append(stack, name)
			root = false
			continue
		}
		parent := textParent()
		switch parent {
		case "NotificationConfiguration":
			if name != "QueueConfiguration" {
				return fmt.Errorf("unsupported notification element <%s>", name)
			}
		case "QueueConfiguration":
			if name != "Id" && name != "Queue" && name != "Event" && name != "Filter" {
				return fmt.Errorf("unsupported queue element <%s>", name)
			}
		case "Filter":
			if name != "S3Key" {
				return fmt.Errorf("unsupported filter element <%s>", name)
			}
		case "S3Key":
			if name != "FilterRule" {
				return fmt.Errorf("unsupported filter rule element <%s>", name)
			}
		case "FilterRule":
			if name != "Name" && name != "Value" {
				return fmt.Errorf("unsupported filter rule field <%s>", name)
			}
		default:
			return fmt.Errorf("unexpected element <%s> inside <%s>", name, parent)
		}
		if len(start.Attr) != 0 {
			for _, attr := range start.Attr {
				if attr.Name.Local != "xmlns" && attr.Name.Space != "xmlns" {
					return fmt.Errorf("unsupported attribute %q", attr.Name.Local)
				}
			}
		}
		stack = append(stack, name)
	}
	if stack != nil && len(stack) != 0 {
		return errors.New("incomplete notification XML")
	}
	if root {
		return errors.New("empty notification XML")
	}
	// Decode into the typed allowlisted model after structural validation.
	return decodeNotificationModel(data, out)
}

func decodeNotificationModel(data []byte, out *sourceNotificationXML) error {
	type queue struct {
		ID     string   `xml:"Id,omitempty"`
		Queue  string   `xml:"Queue"`
		Events []string `xml:"Event"`
		Filter *struct {
			S3Key *struct {
				Rules []struct {
					Name  string `xml:"Name"`
					Value string `xml:"Value"`
				} `xml:"FilterRule"`
			} `xml:"S3Key"`
		} `xml:"Filter,omitempty"`
	}
	var root struct {
		XMLName xml.Name `xml:"NotificationConfiguration"`
		XMLNS   string   `xml:"xmlns,attr,omitempty"`
		Queues  []queue  `xml:"QueueConfiguration"`
	}
	if err := xml.Unmarshal(data, &root); err != nil {
		return err
	}
	out.XMLNS = root.XMLNS
	out.Queues = make([]sourceQueueXML, 0, len(root.Queues))
	for _, q := range root.Queues {
		sq := sourceQueueXML{ID: q.ID, Queue: q.Queue, Events: append([]string(nil), q.Events...)}
		if q.Filter != nil && q.Filter.S3Key != nil {
			f := &sourceNotificationFilter{S3Key: &sourceS3KeyXML{}}
			for _, r := range q.Filter.S3Key.Rules {
				f.S3Key.Rules = append(f.S3Key.Rules, sourceFilterRuleXML{Name: r.Name, Value: r.Value})
			}
			sq.Filter = f
		}
		out.Queues = append(out.Queues, sq)
	}
	return nil
}

func mapSourceWebhookARN(arn string) (string, string, error) {
	if !strings.HasPrefix(arn, "arn:") {
		return "", "", fmt.Errorf("notification ARN %q is malformed", arn)
	}
	parts := strings.Split(arn, ":")
	if len(parts) != 6 {
		return "", "", fmt.Errorf("notification ARN %q is malformed", arn)
	}
	switch parts[1] {
	case "minio":
		if parts[2] != "sqs" || parts[3] != "" && strings.ContainsAny(parts[3], "/ ") || parts[4] == "" || parts[5] != "webhook" {
			return "", "", fmt.Errorf("unsupported MinIO notification ARN %q", arn)
		}
		if strings.ContainsAny(parts[4], "/ ") {
			return "", "", fmt.Errorf("invalid notification target id in %q", arn)
		}
		return "arn:openstor:sqs:" + parts[3] + ":" + parts[4] + ":webhook", parts[4], nil
	case "aws":
		return "", "", fmt.Errorf("standard AWS notification ARN %q is not a target Webhook", arn)
	default:
		return "", "", fmt.Errorf("unsupported notification ARN namespace %q", parts[1])
	}
}

func validateTargetNotificationXML(data []byte) error {
	ids, err := notificationTargetIDs(data)
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		return errors.New("notification XML has no target queue")
	}
	return nil
}

func notificationTargetIDs(data []byte) ([]string, error) {
	var cfg struct {
		Queues []struct {
			Queue string `xml:"Queue"`
		} `xml:"QueueConfiguration"`
	}
	if err := xml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("notification XML: %w", err)
	}
	var ids []string
	for _, q := range cfg.Queues {
		parts := strings.Split(q.Queue, ":")
		if len(parts) != 6 || parts[0] != "arn" || parts[1] != "openstor" || parts[2] != "sqs" || parts[4] == "" || parts[5] != "webhook" {
			return nil, fmt.Errorf("invalid target notification ARN %q", q.Queue)
		}
		ids = append(ids, parts[4])
	}
	if len(ids) == 0 {
		return nil, errors.New("notification XML has no target queue")
	}
	return ids, nil
}
