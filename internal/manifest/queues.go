package manifest

import (
	"regexp"
	"strconv"

	"gopkg.in/yaml.v3"
)

// Queue is one entry of queues:: a queue the workspace should have, made if it has none by that name. A setting the
// file leaves out is nil: a new queue gets the default, an existing one keeps what it has.
type Queue struct {
	Name string
	Line int
	// VisibilityTimeout is how long, in seconds, a message being handled is hidden from others (0–43200).
	VisibilityTimeout *int
	// RetentionHours is how long an unhandled message is kept (1–336).
	RetentionHours *int
	// MaxReceives is how many failed tries a message gets before it moves to the holding queue (1–50).
	MaxReceives *int
}

// QueueTrigger is trigger: { queue: … }: the queue a function handles messages from.
type QueueTrigger struct {
	Name       string `json:"name"`
	BatchSize  *int   `json:"batchSize,omitempty"`
	MaxWaitSec *int   `json:"maxWaitSec,omitempty"`
}

var (
	queueKeys        = []string{"visibilityTimeout", "retentionHours", "maxReceives"}
	queueTriggerKeys = []string{"name", "batchSize", "maxWaitSec"}
	queueHints       = map[string]string{
		"visibilityTimeoutSec": "visibilityTimeout",
		"name":                 "the name is the key under queues",
		"region":               "a queue is made in the function's region, or the workspace's",
	}
	queueNameRe = regexp.MustCompile(`^[a-z0-9_-]{1,64}$`)
)

// CheckQueueName says what's wrong with a queue's name, or "" when it's fine.
func CheckQueueName(name string) string {
	if !queueNameRe.MatchString(name) {
		return "must be 1 to 64 lowercase letters, digits, - or _"
	}
	return ""
}

func (p *parser) queues(v *yaml.Node) []Queue {
	if isNull(v) {
		return nil
	}
	if v.Kind != yaml.MappingNode {
		p.add(v.Line, "queues must list queues by name, e.g. queues: { orders: { maxReceives: 5 } }")
		return nil
	}
	var out []Queue
	p.pairs(v, "queues.", func(name string, k, val *yaml.Node) {
		if msg := CheckQueueName(name); msg != "" {
			p.add(k.Line, "queues.%s: a queue's name %s", name, msg)
			return
		}
		q := Queue{Name: name, Line: k.Line}
		where := "queues." + name + "."
		if isNull(val) {
			out = append(out, q) // orders: with nothing → the defaults
			return
		}
		if val.Kind != yaml.MappingNode {
			p.add(lineOf(k, val), "queues.%s must be the queue's settings, e.g. { visibilityTimeout: 60, maxReceives: 5 } (or {} for the defaults)", name)
			return
		}
		p.pairs(val, where, func(key string, kk, vv *yaml.Node) {
			switch key {
			case "visibilityTimeout":
				q.VisibilityTimeout = p.intIn(vv, 0, 43200, where+"visibilityTimeout must be a number of seconds from 0 to 43200, e.g. 60")
			case "retentionHours":
				q.RetentionHours = p.intIn(vv, 1, 336, where+"retentionHours must be a number of hours from 1 to 336, e.g. 96")
			case "maxReceives":
				q.MaxReceives = p.intIn(vv, 1, 50, where+"maxReceives must be a number of tries from 1 to 50, e.g. 5")
			default:
				p.unknownHint(kk, key, where, queueKeys, queueHints)
			}
		})
		out = append(out, q)
	})
	return out
}

// queueTrigger is trigger.queue: a queue's name, or { name, batchSize, maxWaitSec }.
func (p *parser) queueTrigger(k, v *yaml.Node) *QueueTrigger {
	const form = "trigger.queue must be a queue's name, or { name: orders, batchSize: 10, maxWaitSec: 0 }"
	t := &QueueTrigger{}
	switch {
	case v.Kind == yaml.ScalarNode && !isNull(v):
		t.Name = v.Value
	case v.Kind == yaml.MappingNode:
		p.pairs(v, "trigger.queue.", func(key string, kk, vv *yaml.Node) {
			switch key {
			case "name":
				t.Name, _ = p.text(kk, vv, "trigger.queue.name must be a queue's name, e.g. orders")
			case "batchSize":
				t.BatchSize = p.intIn(vv, 1, 10, "trigger.queue.batchSize must be a number of messages from 1 to 10")
			case "maxWaitSec":
				t.MaxWaitSec = p.intIn(vv, 0, 20, "trigger.queue.maxWaitSec must be a number of seconds from 0 to 20")
			default:
				p.unknown(kk, key, "trigger.queue.", queueTriggerKeys)
			}
		})
		if t.Name == "" && !p.hasProblemAbout("trigger.queue.name") {
			p.add(lineOf(k, v), "trigger.queue needs the queue's name: { name: orders }")
			return nil
		}
	default:
		p.add(lineOf(k, v), "%s", form)
		return nil
	}
	if t.Name != "" {
		if msg := CheckQueueName(t.Name); msg != "" {
			p.add(lineOf(k, v), "trigger.queue: the queue's name %s", msg)
			return nil
		}
	}
	return t
}

// intIn is a whole number from lo to hi, or nil (with msg) when it isn't one.
func (p *parser) intIn(v *yaml.Node, lo, hi int, msg string) *int {
	if v.Kind != yaml.ScalarNode || v.Tag != "!!int" {
		p.add(v.Line, "%s", msg)
		return nil
	}
	n, err := strconv.Atoi(v.Value)
	if err != nil || n < lo || n > hi {
		p.add(v.Line, "%s", msg)
		return nil
	}
	return &n
}
