package store

import "testing"

func TestDeploymentCommitSurvivesReopen(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	s, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.BeginDeployment(ctx, "first", []byte("pending")); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if err := s.FinishDeployment(ctx, "g", "stale", []byte("unsafe"), nil); err == nil {
		t.Fatal("stale transaction")
	}
	if err := s.FinishDeployment(ctx, "g", "first", []byte("unsafe"), map[string]string{"a": "same", "b": "same"}); err == nil {
		t.Fatal("duplicate key")
	}
	data, err := s.PendingDeployment(ctx)
	if err != nil || string(data) != "pending" {
		t.Fatal(err, string(data))
	}
	if groups, e := s.Deployments(ctx); e != nil || len(groups) != 0 {
		t.Fatal(e, groups)
	}
	if keys, e := s.FleetKeys(ctx); e != nil || len(keys) != 0 {
		t.Fatal(e, keys)
	}
	if err := s.FinishDeployment(ctx, "g", "first", []byte("installed"), map[string]string{"a": "key-a", "b": "key-b"}); err != nil {
		t.Fatal(err)
	}
	if data, e := s.PendingDeployment(ctx); e != nil || len(data) > 0 {
		t.Fatal(e)
	}
	if groups, e := s.Deployments(ctx); e != nil || string(groups["g"]) != "installed" {
		t.Fatal(e, groups)
	}
}

func TestMembershipCommitAtomic(t *testing.T) {
	ctx := t.Context()
	s, e := Open(ctx, t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer func() { _ = s.Close() }()
	if s.EnrollGroup(ctx, map[string]string{"a": "ka", "b": "kb"}) != nil || s.BeginDeployment(ctx, "x", []byte("intent")) != nil {
		t.Fatal("setup")
	}
	for _, pair := range [][2]string{{"wrong", "kc"}, {"kb", "ka"}, {"kb", "kc"}} {
		err := s.CommitMembership(ctx, "group", "x", []byte("next"), map[string]string{"c": pair[1]}, map[string]string{"b": pair[0]}, []byte("retire"))
		jobs, readErr := s.Retirements(ctx)
		if readErr != nil || err != nil && len(jobs) != 0 || err == nil && string(jobs["x"]) != "retire" {
			t.Fatal(readErr, err, jobs)
		}
		keys, e := s.FleetKeys(ctx)
		pending, pErr := s.PendingDeployment(ctx)
		if e != nil || pErr != nil || len(keys) != 2 || keys["a"] != "ka" {
			t.Fatal(e, pErr, keys)
		}
		if pair[0] == "kb" && pair[1] == "kc" {
			if err != nil || keys["c"] != "kc" || len(pending) > 0 {
				t.Fatal(err, keys)
			}
		} else if err == nil || keys["b"] != "kb" || string(pending) != "intent" {
			t.Fatal("partial commit", keys)
		}
	}
}
