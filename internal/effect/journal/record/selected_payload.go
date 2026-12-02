package record

// SelectedPayload is a private journal image address and its independent
// byte evidence. It grants no authority over the host placement.
type SelectedPayload struct {
	Name   string
	Size   int64
	Digest string
}

// SelectedPayloadRecord is only the common image-store/retirement contract;
// effect-specific readers choose and validate their own versioned records.
type SelectedPayloadRecord interface {
	Encode() ([]byte, error)
	Payloads() []SelectedPayload
}

func (r Skill) Payloads() []SelectedPayload {
	var out []SelectedPayload
	for _, b := range r.Blobs() {
		out = append(out, SelectedPayload{b.Name, b.State.Size, b.State.Digest})
	}
	return out
}

func (r SelectedFile) Payloads() []SelectedPayload {
	var out []SelectedPayload
	for _, b := range r.Blobs() {
		out = append(out, b.Payload())
	}
	return out
}

func (b SelectedFileBlob) Payload() SelectedPayload {
	return SelectedPayload{b.Name, b.Image.Size, b.Image.Digest}
}
