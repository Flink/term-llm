package core

import "context"

// ModelSelection is the model configuration resolved by a provider for a request.
// An empty ServiceTier means the provider sent no speed override.
type ModelSelection struct {
	Model       string `json:"model"`
	Effort      string `json:"effort,omitempty"`
	ServiceTier string `json:"service_tier,omitempty"`
}

// StreamWithModelSelection exposes the actual wire selection without a separate
// catalog lookup. Use only for streams that need no optional tool bridge APIs.
func StreamWithModelSelection(stream Stream, selection ModelSelection, err error) (Stream, error) {
	if err != nil {
		return stream, err
	}
	return selectedModelStream{stream, selection}, nil
}

type selectedModelStream struct {
	Stream
	selection ModelSelection
}

type selectionObserverKey struct{}

type modelSelectionObserver struct {
	sessionID string
	observe   func(context.Context, ModelSelection)
}

// WithModelSelectionObserver observes completed main-model requests in the
// engine, not helper requests (e.g. titles or out-of-band compaction).
func WithModelSelectionObserver(ctx context.Context, sessionID string, observe func(context.Context, ModelSelection)) context.Context {
	return context.WithValue(ctx, selectionObserverKey{}, modelSelectionObserver{sessionID, observe})
}

// ObserveStreamModelSelection delivers a completed turn's resolved configuration.
func ObserveStreamModelSelection(ctx context.Context, sessionID string, stream Stream) {
	if selected, ok := stream.(selectedModelStream); ok {
		if observer, ok := ctx.Value(selectionObserverKey{}).(modelSelectionObserver); ok && observer.sessionID == sessionID {
			observer.observe(ctx, selected.selection)
		}
	}
}
