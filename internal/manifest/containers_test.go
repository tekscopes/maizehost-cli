package manifest

import (
	"strings"
	"testing"
)

// containers: (8 Dec 2026).

func TestContainersListForm(t *testing.T) {
	m, ps := parse(t, `containers:
  - name: web
    image: ghcr.io/acme/web:1.4
    port: 8080
    size: small
    copies: 2
    env: { KEY: value, LOG_LEVEL: info }
    secrets: [DB_URL]
  - name: worker
    image: acme/worker:latest
    port: 9000
    cpu: 0.5
    memory: 1024
    region: lagos
`)
	if ps != nil {
		t.Fatal(ps)
	}
	if len(m.Containers) != 2 || m.Function != "" {
		t.Fatalf("containers %+v", m.Containers)
	}
	c := m.Containers[0]
	if c.Name != "web" || c.Line != 2 || c.Image != "ghcr.io/acme/web:1.4" || c.Port != 8080 || c.Size != "small" || *c.Copies != 2 ||
		c.Env["KEY"] != "value" || len(c.Env) != 2 || len(c.Secrets) != 1 || c.Secrets[0] != "DB_URL" || !c.HasSettings() {
		t.Fatalf("web %+v", c)
	}
	c = m.Containers[1]
	if c.Name != "worker" || *c.CPU != 0.5 || *c.Memory != 1024 || c.Copies != nil || c.Env != nil || c.Secrets != nil || c.HasSettings() || c.Region != "lagos" {
		t.Fatalf("worker %+v", c)
	}
}

func TestContainersByName(t *testing.T) {
	m, ps := parse(t, "function: api\ncontainers:\n  web: { image: nginx:1.27, port: 80, size: small }\n")
	if ps != nil {
		t.Fatal(ps)
	}
	if len(m.Containers) != 1 || m.Containers[0].Name != "web" || m.Containers[0].Image != "nginx:1.27" {
		t.Fatalf("%+v", m.Containers)
	}
}

func TestContainerProblems(t *testing.T) {
	for text, want := range map[string]string{
		"containers: web": "containers must list containers",
		"containers:\n  - { image: a, port: 80, size: s }":                                                            "each container needs name",
		"containers:\n  - { name: Web, image: a, port: 80, size: s }":                                                 "must be 2 to 40 lowercase letters",
		"containers:\n  - { name: web, port: 80, size: s }":                                                           "image is required",
		"containers:\n  - { name: web, image: a, size: s }":                                                           "port is required",
		"containers:\n  - { name: web, image: a, port: 70000, size: s }":                                              "port must be the port",
		"containers:\n  - { name: web, image: a, port: 80 }":                                                          "size is required",
		"containers:\n  - { name: web, image: a, port: 80, size: s, cpu: 1, memory: 2 }":                              "give size, or cpu and memory, not both",
		"containers:\n  - { name: web, image: a, port: 80, cpu: 0.25 }":                                               "cpu and memory go together",
		"containers:\n  - { name: web, image: a, port: 80, size: s, copies: 99 }":                                     "copies must be how many copies run",
		"containers:\n  - { name: web, image: a, port: 80, size: s, replicas: 2 }":                                    "it's containers.web.copies",
		"containers:\n  - { name: web, image: a, port: 80, size: s, secrets: { DB_URL: x } }":                         "never put a secret's value",
		"containers:\n  - { name: web, image: a, port: 80, size: s, secrets: [db-url] }":                              "the entry is not shown",
		"containers:\n  - { name: web, image: a, port: 80, size: s, env: { A: 1 }, secrets: [A] }":                    "A is in both env and secrets",
		"containers:\n  - { name: web, image: a, port: 80, size: s }\n  - { name: web, image: b, port: 80, size: s }": "web is given twice",
		"containers:\n  web: { name: web, image: a, port: 80, size: s }":                                              "the name is the key under containers",
		"containers:\n  - { name: web, image: a, port: 80, size: s, password: hunter2 }":                              "private images aren't supported yet",
		"containers:\n  - { name: web, image: a, port: 80, size: s }\nruntime: nodejs20":                              "runtime describes a function",
	} {
		_, ps := parse(t, text)
		if ps == nil || !strings.Contains(ps.Error(), want) {
			t.Errorf("%q: got %v, want %q", text, ps, want)
		}
		if ps != nil && strings.Contains(ps.Error(), "hunter2") {
			t.Errorf("%q: the value was shown: %v", text, ps)
		}
	}
}
