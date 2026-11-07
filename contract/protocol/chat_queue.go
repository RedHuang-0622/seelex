package model

// ChatQueueItem is one authoritative queued input together with the client
// submission identity that created it. InputQueue remains the string-only
// compatibility projection for older consumers.
type ChatQueueItem struct {
	ClientMsgIDs []string `json:"client_msg_ids,omitempty"`
	Content      string   `json:"content"`
}
