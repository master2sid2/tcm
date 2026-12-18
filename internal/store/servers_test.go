package store

import (
	"path/filepath"
	"testing"
)

func TestApplySyncMissingActions(t *testing.T) {
	st, err := Open(t.Context(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	sv := &Server{Name: "app", Slug: "app", APIURL: "http://app:8080", AuthType: AuthNone, UpstreamMode: UpstreamAuto,
		UpstreamScheme: "http", UpstreamPort: 80, AutoPublish: true, Enabled: true}
	if err := st.CreateServer(t.Context(), sv); err != nil {
		t.Fatal(err)
	}
	route := func(name string) *Route {
		return &Route{Protocol: ProtoHTTP, SourceName: name, Rule: "Host(`" + name + "`)"}
	}
	sync := func(action string, names ...string) SyncStats {
		t.Helper()
		res := &SyncResult{MissingAction: action}
		for _, n := range names {
			res.Routes = append(res.Routes, route(n))
		}
		stats, err := st.ApplySync(t.Context(), sv, res)
		if err != nil {
			t.Fatal(err)
		}
		return stats
	}
	byName := func() map[string]*Route {
		rs, err := st.ListRoutes(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		m := map[string]*Route{}
		for _, r := range rs {
			m[r.SourceName] = r
		}
		return m
	}

	if s := sync(MissingKeep, "a", "b", "c"); s.Added != 3 {
		t.Fatalf("added = %+v", s)
	}
	if s := sync(MissingKeep, "a", "c"); s.Missing != 1 {
		t.Fatalf("keep: %+v", s)
	}
	if b := byName()["b"]; !b.Missing || !b.Enabled {
		t.Fatalf("keep: b = %+v", b)
	}
	if s := sync(MissingDisable, "a"); s.Missing != 1 {
		t.Fatalf("disable: %+v", s)
	}
	m := byName()
	if c := m["c"]; !c.Missing || c.Enabled {
		t.Fatalf("disable: c = %+v", c)
	}
	if b := m["b"]; !b.Enabled {
		t.Fatalf("disable must not touch routes already missing: %+v", b)
	}
	// c returns: no longer missing, still disabled.
	sync(MissingDisable, "a", "c")
	if c := byName()["c"]; c.Missing || c.Enabled {
		t.Fatalf("returned: c = %+v", c)
	}
	if s := sync(MissingDelete, "a"); s.Deleted != 2 {
		t.Fatalf("delete: %+v", s)
	}
	if m := byName(); len(m) != 1 || m["a"] == nil {
		t.Fatalf("after delete: %v", m)
	}
}
