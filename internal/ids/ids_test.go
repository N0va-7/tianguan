package ids

import "testing"

func TestULIDShapeAndUniqueness(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 1000; i++ {
		id := ULID()
		if len(id) != 26 {
			t.Fatalf("len %d", len(id))
		}
		if seen[id] {
			t.Fatalf("duplicate ulid %s", id)
		}
		seen[id] = true
	}
}
