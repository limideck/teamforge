package codeintel

import "context"

// Chunk represents a semantic unit of code or text.
type Chunk struct {
	ID        uint64
	Path      string
	Content   string
	StartLine int
	EndLine   int
}

// Searcher indexes chunks and retrieves relevant results for a query.
type Searcher interface {
	Index(ctx context.Context, chunks []Chunk) error
	Search(ctx context.Context, query string, n int) ([]Chunk, error)
	Close() error
}

// Embedder produces vector embeddings for text.
// Implementations are decoupled from any specific provider so TeamForge can
// plug in Ollama, OpenAI, or TeamForge's embedding pipeline.
type Embedder interface {
	Embed(ctx context.Context, text string) ([]float32, error)
	Dimensions() int
	// Model returns the vector-space key (e.g. "model@dim") recorded by the
	// embedder, used as the model column when persisting to the store. Embedders
	// that do not track a space return "".
	Model() string
}
