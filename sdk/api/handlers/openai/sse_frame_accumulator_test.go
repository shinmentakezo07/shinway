package openai

import "testing"

func TestSSEFrameAccumulatorReturnsDistinctFramesFromOneChunk(t *testing.T) {
	acc := &sseFrameAccumulator{}
	chunk := []byte("data: {\"frame\":1}\n\ndata: {\"frame\":2}\n\n")
	frames := acc.AddChunk(chunk)
	if len(frames) != 2 {
		t.Fatalf("AddChunk() returned %d frames, want 2", len(frames))
	}
	want := []string{"data: {\"frame\":1}\n\n", "data: {\"frame\":2}\n\n"}
	for i, frame := range frames {
		if got := string(frame); got != want[i] {
			t.Fatalf("frame %d = %q, want %q", i, got, want[i])
		}
	}
}

func TestSSEFrameAccumulatorFlushReturnsDistinctFrames(t *testing.T) {
	acc := &sseFrameAccumulator{pending: []byte("data: {\"frame\":1}\n\ndata: {\"frame\":2}\n\n")}
	frames := acc.Flush()
	if len(frames) != 2 {
		t.Fatalf("Flush() returned %d frames, want 2", len(frames))
	}
	want := []string{"data: {\"frame\":1}\n\n", "data: {\"frame\":2}\n\n"}
	for i, frame := range frames {
		if got := string(frame); got != want[i] {
			t.Fatalf("flush frame %d = %q, want %q", i, got, want[i])
		}
	}
}
