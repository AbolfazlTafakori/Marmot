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
