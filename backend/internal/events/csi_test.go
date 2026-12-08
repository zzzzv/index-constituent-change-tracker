package events

import (
	"testing"

	"index-tracker/internal/model"
	"index-tracker/internal/source/csindex"
)

func TestDiffSample(t *testing.T) {
	current := []csindex.SampleMember{
		{Code: "00285", Name: "比亚迪电子"},
		{Code: "02357", Name: "中航科工"},
		{Code: "09999", Name: "网易"},
	}
	next := []csindex.SampleMember{
		{Code: "01797", Name: "东方甄选"},
		{Code: "09999", Name: "网易"},
		{Code: "00285", Name: "比亚迪电子"},
	}

	added, removed := diffSample(current, next)
	if len(added) != 1 || added[0].Code != "01797" || added[0].Name != "东方甄选" {
		t.Fatalf("added = %+v, want only 01797", added)
	}
	if len(removed) != 1 || removed[0].Code != "02357" {
		t.Fatalf("removed = %+v, want only 02357", removed)
	}
	if added[0].Weight != 0 || removed[0].Weight != 0 {
		t.Fatalf("weight should stay zero: added=%+v removed=%+v", added, removed)
	}
}

func TestDiffSampleNoChange(t *testing.T) {
	sample := []csindex.SampleMember{
		{Code: "09999", Name: "网易"},
		{Code: "00285", Name: "比亚迪电子"},
	}
	added, removed := diffSample(sample, append([]csindex.SampleMember(nil), sample...))
	if len(added) != 0 || len(removed) != 0 {
		t.Fatalf("added = %+v, removed = %+v, want both empty", added, removed)
	}
}

func TestDiffSampleSortsByCode(t *testing.T) {
	current := []csindex.SampleMember{{Code: "00001"}}
	next := []csindex.SampleMember{
		{Code: "00001"},
		{Code: "09999"},
		{Code: "01888"},
		{Code: "01797"},
	}
	added, _ := diffSample(current, next)
	want := []string{"01797", "01888", "09999"}
	if len(added) != len(want) {
		t.Fatalf("added = %+v, want %v", added, want)
	}
	for i, code := range want {
		if added[i].Code != code {
			t.Fatalf("added[%d] = %s, want %s", i, added[i].Code, code)
		}
	}
}

func TestUpsertEvent(t *testing.T) {
	files := map[string]*model.EventsFile{}
	ev := model.Event{
		ID:            "931573-20261214-semi-annual",
		IndexCode:     "931573",
		Kind:          model.KindSemiAnnual,
		EffectiveDate: 20261214,
		Added:         []model.Member{{Code: "01797", Name: "东方甄选"}},
	}

	if !upsertEvent(files, ev) {
		t.Fatal("first upsert should report a change")
	}
	if len(files["931573"].Events) != 1 {
		t.Fatalf("events = %d, want 1", len(files["931573"].Events))
	}
	if upsertEvent(files, ev) {
		t.Fatal("identical upsert should report no change")
	}

	ev.Added = []model.Member{{Code: "01797", Name: "东方甄选"}, {Code: "01888", Name: "建滔积层板"}}
	if !upsertEvent(files, ev) {
		t.Fatal("changed members should overwrite the pending event")
	}
	events := files["931573"].Events
	if len(events) != 1 {
		t.Fatalf("events = %d, want 1 (overwrite, not append)", len(events))
	}
	if len(events[0].Added) != 2 {
		t.Fatalf("added = %+v, want 2 members", events[0].Added)
	}
}
