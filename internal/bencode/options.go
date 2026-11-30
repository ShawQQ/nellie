package bencode

const (
	maximumRecursionDepth = 100
	maxNumLen             = 24
)

type DecoderOptions struct {
	MaxDepth    int
	LenientInts bool
	MaxNumLen   int
}

func (o DecoderOptions) maxDepth() int {
	if o.MaxDepth == 0 {
		return maximumRecursionDepth
	}
	return o.MaxDepth
}

func (o DecoderOptions) maxNumLen() int {
	if o.MaxNumLen == 0 {
		return maxNumLen
	}
	return o.MaxNumLen
}

type EncoderOptions struct {
	MaxDepth int
}

func (o EncoderOptions) maxDepth() int {
	if o.MaxDepth == 0 {
		return maximumRecursionDepth
	}
	return o.MaxDepth
}
