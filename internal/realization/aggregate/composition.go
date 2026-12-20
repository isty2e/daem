package aggregate

import "fmt"

// Composition identifies one proposal for one assessment. A new selection,
// diagnostic retry or dispatch creates a new request even for an equal Plan.
type Composition struct {
	plan Plan
}

type renderAttempt struct {
	image Document
}

func (plan Plan) Composition() *Composition { return &Composition{plan: plan} }

func (c *Composition) Plan() Plan { return c.plan }

// Render checks the codec's reply against both this request and the image
// actually supplied. Selection equality alone misses edits to unrelated keys.
func (c *Composition) Render(codec Codec, image Document) (RenderedDocument, *CodecFailure) {
	plan := c.plan
	plan.attempt = &renderAttempt{image: image}
	rendered, failure := codec.Render(image, plan)
	if failure != nil {
		return RenderedDocument{}, failure
	}
	if rendered.attempt != plan.attempt {
		return RenderedDocument{}, &CodecFailure{reason: CodecFailurePreservationUndefined}
	}
	rendered.attempt = nil
	rendered.request = c
	return rendered, nil
}

// RenderedFrom is the codec reply. An ordinary candidate constructed for
// validation or recovery cannot serve as a reply to a composition request.
func (plan Plan) RenderedFrom(source, after Document, expected Snapshot) (RenderedDocument, error) {
	rendered, err := NewRenderedDocument(after, plan, expected)
	if err != nil {
		return RenderedDocument{}, err
	}
	if plan.attempt != nil && !plan.attempt.image.Equal(source) {
		return RenderedDocument{}, fmt.Errorf("aggregate render source differs from the requested image")
	}
	rendered.attempt = plan.attempt
	return rendered, nil
}

// CompositionResult exposes only the normalization of a checked render.
type CompositionResult struct {
	request  *Composition
	expected Snapshot
}

func (rendered RenderedDocument) Result() CompositionResult {
	return CompositionResult{request: rendered.request, expected: rendered.expected}
}

func (c *Composition) Expected(result CompositionResult) (Snapshot, bool) {
	if c == nil || result.request != c {
		return Snapshot{}, false
	}
	return result.expected, true
}
