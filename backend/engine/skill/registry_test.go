package skill

import "testing"

func TestRegistryPluginSkillsOverrideGlobal(t *testing.T) {
	r := NewRegistry()
	r.Register(Skill{Name: "review", Description: "global"})
	r.SetPluginSkills("cad", []Skill{{Name: "review", Description: "cad"}, {Name: "draw"}})
	r.ActivatePlugin("cad")

	got, ok := r.Get("review")
	if !ok || got.Description != "cad" || r.Count() != 2 {
		t.Fatalf("unexpected active registry: got=%#v ok=%v count=%d", got, ok, r.Count())
	}
	r.DeactivatePlugin()
	got, ok = r.Get("review")
	if !ok || got.Description != "global" || r.Count() != 1 {
		t.Fatalf("unexpected global registry: got=%#v ok=%v count=%d", got, ok, r.Count())
	}
}

func TestRegistryReloadPreservesManualSkills(t *testing.T) {
	r := NewRegistry()
	r.Register(Skill{Name: "manual"})
	if err := r.AddLoader(NewLoader(t.TempDir())); err != nil {
		t.Fatal(err)
	}
	if err := r.Reload(); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.Get("manual"); !ok {
		t.Fatal("manual skill was lost during reload")
	}
}

func TestRegistryLoadedAndPluginLifecycle(t *testing.T) {
	root := t.TempDir()
	mustMkdir(t, root+"/loaded")
	mustWrite(t, root+"/loaded/"+instructionFile, "# Loaded\n")
	r := NewRegistry()
	if err := r.AddLoader(NewLoader(root)); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.Get("loaded"); !ok {
		t.Fatal("loaded skill missing")
	}
	r.SetPluginSkills("cad", []Skill{{Name: "draw"}})
	r.ActivatePlugin("cad")
	if _, ok := r.Get("draw"); !ok {
		t.Fatal("plugin skill missing")
	}
	r.ClearPluginSkills("cad")
	if _, ok := r.Get("draw"); ok {
		t.Fatal("plugin skill was not cleared")
	}
	r.Remove("loaded")
	if _, ok := r.Get("loaded"); ok {
		t.Fatal("loaded skill was not removed")
	}
}

func TestRegistryAllReturnsZeroCopyImmutableSnapshot(t *testing.T) {
	r := NewRegistry()
	if got := r.All(); got == nil || len(got) != 0 {
		t.Fatalf("empty All() = %#v, want non-nil empty slice", got)
	}

	r.Register(Skill{Name: "beta", Description: "b"})
	r.Register(Skill{Name: "alpha", Description: "a"})

	first := r.All()
	second := r.All()
	if len(first) != 2 || first[0].Name != "alpha" || first[1].Name != "beta" {
		t.Fatalf("unexpected sorted snapshot: %#v", first)
	}
	if &first[0] != &second[0] {
		t.Fatalf("expected zero-copy shared snapshot across consecutive All() calls")
	}
	if cap(first) != len(first) {
		t.Fatalf("expected cap(snapshot)==len(snapshot) to prevent append aliasing, got cap=%d len=%d", cap(first), len(first))
	}

	// Mutating registry publishes a new snapshot without modifying the previous one.
	r.Register(Skill{Name: "gamma", Description: "g"})
	third := r.All()
	if len(first) != 2 || first[0].Name != "alpha" || first[1].Name != "beta" {
		t.Fatalf("previous snapshot mutated: %#v", first)
	}
	if len(third) != 3 || third[2].Name != "gamma" {
		t.Fatalf("new snapshot = %#v", third)
	}
	if &first[0] == &third[0] {
		t.Fatalf("expected new backing array after mutation")
	}
}
