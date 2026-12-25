package wishes

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
)

type memory struct {
	look   Look
	stored []Stored
}

func (m *memory) Look(context.Context, uuid.UUID) (Look, error) { return m.look.clone(), nil }
func (m *memory) SaveLook(_ context.Context, _ uuid.UUID, _, after Look) error {
	m.look = after
	return nil
}
func (m *memory) Add(_ context.Context, _ uuid.UUID, s Stored) error {
	m.stored = append(m.stored, s)
	return nil
}
func (m *memory) List(context.Context, uuid.UUID, int) ([]Stored, error) { return m.stored, nil }
func (m *memory) Get(_ context.Context, _, id uuid.UUID) (Stored, error) {
	if i := slices.IndexFunc(m.stored, func(s Stored) bool { return s.ID == id }); i >= 0 {
		return m.stored[i], nil
	}
	return Stored{}, ErrNotFound
}
func (m *memory) Undo(_ context.Context, _, id uuid.UUID, at time.Time) (bool, error) {
	i := slices.IndexFunc(m.stored, func(s Stored) bool { return s.ID == id })
	m.stored[i].Undone = &at
	return true, nil
}
func (*memory) Seal(_ context.Context, _ uuid.UUID, _ string, b []byte) ([]byte, error) {
	return b, nil
}
func (*memory) Open(_ context.Context, _ uuid.UUID, _ string, b []byte) ([]byte, error) {
	return b, nil
}

func TestTellAndUndo(t *testing.T) {
	m := &memory{look: Look{Titles: []string{"Backend Engineer"}, Places: []string{"Berlin", "Hamburg"}, MinSalary: 70000}}
	s := NewService(m, m, m)
	s.now = func() time.Time { return thursday }
	user := uuid.New()
	first, err := s.Tell(t.Context(), user, "Nur Leipzig, ab 80k, keine Beratungen", time.UTC)
	if err != nil || len(first.Done) != 3 || fmt.Sprint(m.look.Places) != "[Leipzig]" || m.look.MinSalary != 80000 {
		t.Fatalf("%+v %v %+v", first, err, m.look)
	}
	if _, err := s.Tell(t.Context(), user, "auch Dresden, no gambling", time.UTC); err != nil {
		t.Fatal(err)
	}
	if err := s.Undo(t.Context(), user, first.ID); err != nil {
		t.Fatal(err)
	}
	// the places from before are back, the later wish stays
	if fmt.Sprint(m.look.Places) != "[Berlin Hamburg Dresden]" || m.look.MinSalary != 70000 || fmt.Sprint(m.look.NotKinds) != "[gambling]" {
		t.Errorf("after undo %+v", m.look)
	}
	if err := s.Undo(t.Context(), user, first.ID); !errors.Is(err, ErrUndone) {
		t.Errorf("second undo: %v", err)
	}
	again, err := s.Tell(t.Context(), user, "kein Glücksspiel und keine Überstunden", time.UTC)
	if err != nil || len(again.Done) != 0 || len(again.Already) != 1 || len(again.Unknown) != 1 || len(m.stored) != 2 {
		t.Errorf("%+v %v, %d stored", again, err, len(m.stored))
	}
	list, err := s.List(t.Context(), user, 10)
	if err != nil || len(list) != 2 || !list[0].Undone || list[0].Said != "Nur Leipzig, ab 80k, keine Beratungen" {
		t.Errorf("%+v %v", list, err)
	}
}
