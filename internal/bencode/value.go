package bencode

type BencodeValue interface {
	isValue()
}
type (
	BencodeInt                        int64
	BencodeString                     string
	BencodeList[T BencodeValue]       []T
	BencodeDictionary[T BencodeValue] map[string]T
)

func (BencodeInt) isValue()           {}
func (BencodeString) isValue()        {}
func (BencodeList[T]) isValue()       {}
func (BencodeDictionary[T]) isValue() {}
