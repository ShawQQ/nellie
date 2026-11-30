package bencode

const (
	maximumRecursionDepth = 100
	strict                = true
	maxNumLen             = 24
)

type DecoderOptions struct {
	MaxDepth  int64
	Strict    bool
	MaxNumLen int64
}

func DefaultDecoderOptions() DecoderOptions {
	return DecoderOptions{
		MaxDepth:  maximumRecursionDepth,
		Strict:    strict,
		MaxNumLen: maxNumLen,
	}
}

type EncoderOptions struct {
	MaxNumLen int64
}

func DefaultEncoderOptions() EncoderOptions {
	return EncoderOptions{
		MaxNumLen: maxNumLen,
	}
}
