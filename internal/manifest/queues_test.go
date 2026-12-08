package manifest

import "testing"

const workerYAML = `function: orders-worker
runtime: nodejs20
handler: index.handler
timeout: 60
trigger:
  queue: { name: orders, batchSize: 5, maxWaitSec: 2 }
queues:
  orders:
    visibilityTimeout: 90
    retentionHours: 48
    maxReceives: 3
  audit: {}
  emails:
`

func TestQueuesAndAQueueTrigger(t *testing.T) {
	m, ps := parse(t, workerYAML)
	if ps != nil {
		t.Fatal(ps)
	}
	if len(m.Queues) != 3 || m.Queues[0].Name != "orders" || m.Queues[1].Name != "audit" || m.Queues[2].Name != "emails" || m.Queues[0].Line != 8 {
		t.Fatalf("queues %+v", m.Queues)
	}
	q := m.Queues[0]
	if *q.VisibilityTimeout != 90 || *q.RetentionHours != 48 || *q.MaxReceives != 3 {
		t.Fatalf("orders %+v", q)
	}
	if a := m.Queues[1]; a.VisibilityTimeout != nil || a.RetentionHours != nil || a.MaxReceives != nil {
		t.Fatalf("audit takes the defaults: %+v", a)
	}
	tr := m.Trigger
	if tr.Kind != "queue" || tr.Queue == nil || tr.Queue.Name != "orders" || *tr.Queue.BatchSize != 5 || *tr.Queue.MaxWaitSec != 2 {
		t.Fatalf("trigger %+v %+v", tr, tr.Queue)
	}

	// The short form: just the queue's name.
	m, ps = parse(t, "function: w\ntrigger:\n  queue: orders\n")
	if ps != nil || m.Trigger.Kind != "queue" || m.Trigger.Queue.Name != "orders" || m.Trigger.Queue.BatchSize != nil {
		t.Fatalf("%v %+v", ps, m)
	}
}

func TestQueuesOnlyFile(t *testing.T) {
	m, ps := parse(t, "queues:\n  orders: { maxReceives: 5 }\n")
	if ps != nil || m.Function != "" || len(m.Queues) != 1 {
		t.Fatalf("%v %+v", ps, m)
	}
	wantProblem(t, "queues: {}\n", "line 1: the file has no function, and lists no APIs, queues, databases or containers: there's nothing to deploy")
	wantProblem(t, "queues:\n  orders: {}\nruntime: nodejs20\n", "line 3: runtime describes a function, but the file has no function")
	// APIs and queues together, no function: each route names its function.
	if _, ps := parse(t, "queues:\n  orders: {}\napis:\n  shop:\n    routes:\n      GET /a: { function: reader }\n"); ps != nil {
		t.Fatal(ps)
	}
}

func TestQueueProblems(t *testing.T) {
	for text, want := range map[string]string{
		"queues: [orders]\n":                                            "line 1: queues must list queues by name",
		"queues:\n  Orders: {}\n":                                       "line 2: queues.Orders: a queue's name must be 1 to 64 lowercase letters, digits, - or _",
		"queues:\n  orders: 5\n":                                        "line 2: queues.orders must be the queue's settings",
		"queues:\n  orders: { visibilityTimeout: 43201 }\n":             "line 2: queues.orders.visibilityTimeout must be a number of seconds from 0 to 43200",
		"queues:\n  orders: { visibilityTimeout: \"30\" }\n":            "queues.orders.visibilityTimeout must be a number of seconds",
		"queues:\n  orders: { retentionHours: 0 }\n":                    "queues.orders.retentionHours must be a number of hours from 1 to 336",
		"queues:\n  orders: { maxReceives: 51 }\n":                      "queues.orders.maxReceives must be a number of tries from 1 to 50",
		"queues:\n  orders: { visibilityTimeoutSec: 30 }\n":             "unknown key queues.orders.visibilityTimeoutSec (in maizehost.yaml it's queues.orders.visibilityTimeout)",
		"queues:\n  orders: { region: x }\n":                            "unknown key queues.orders.region (a queue is made in the function's region",
		"queues:\n  orders: { maxRecieves: 5 }\n":                       "did you mean queues.orders.maxReceives?",
		"function: w\ntrigger:\n  queue: { batchSize: 5 }\n":            "line 3: trigger.queue needs the queue's name",
		"function: w\ntrigger:\n  queue: { name: o, batchSize: 11 }\n":  "trigger.queue.batchSize must be a number of messages from 1 to 10",
		"function: w\ntrigger:\n  queue: { name: o, maxWaitSec: 21 }\n": "trigger.queue.maxWaitSec must be a number of seconds from 0 to 20",
		"function: w\ntrigger:\n  queue: { name: o, size: 1 }\n":        "unknown key trigger.queue.size",
		"function: w\ntrigger:\n  queue: Orders\n":                      "trigger.queue: the queue's name must be 1 to 64 lowercase letters",
		"function: w\ntrigger:\n  queue: [a]\n":                         "trigger.queue must be a queue's name, or { name: orders",
		"function: w\ntrigger:\n  qeue: orders\n":                       "unknown key trigger.qeue (did you mean trigger.queue?)",
		"function: w\ntrigger:\n  queue: o\n  http: {}\n":               "trigger takes exactly one of http, schedule or queue",
	} {
		wantProblem(t, text, want)
	}
}
