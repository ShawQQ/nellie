package bencode

const (
	maximumRecursionDepth = 100
	strict                = true
)

type DecoderOptions struct {
	MaxDepth int64
	Strict   bool
}
