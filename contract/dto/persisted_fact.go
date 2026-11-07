package dto

// PersistedFact is the durable watermark returned after a message or draft
// write. PersistedSeq is the last source seq assigned by the session store.
type PersistedFact struct {
	Written      int    `json:"written"`
	PersistedSeq uint64 `json:"persisted_seq,omitempty"`
}

// Empty reports whether the write assigned no durable rows.
func (fact PersistedFact) Empty() bool {
	return fact.Written == 0 && fact.PersistedSeq == 0
}
