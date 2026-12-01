package bencode

type BencodeValue interface {
	isValue()
}
type (
	BencodeInt        int64
	BencodeString     string
	BencodeList       []BencodeValue
	BencodeDictionary map[string]BencodeValue
)

func (BencodeInt) isValue()        {}
func (BencodeString) isValue()     {}
func (BencodeList) isValue()       {}
func (BencodeDictionary) isValue() {}
