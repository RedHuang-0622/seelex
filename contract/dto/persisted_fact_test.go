package dto

import "testing"

func TestPersistedFactEmpty(t *testing.T) {
	if !(PersistedFact{}).Empty() {
		t.Fatal("zero fact must be empty")
	}
	if (PersistedFact{Written: 1}).Empty() {
		t.Fatal("written rows must not be empty")
	}
	if (PersistedFact{PersistedSeq: 3}).Empty() {
		t.Fatal("durable watermark must not be empty")
	}
}
