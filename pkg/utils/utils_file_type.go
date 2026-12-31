package utils

import (
	"bytes"
	"encoding/hex"
	"slices"
	"strings"

	"lark/pkg/proto/pb_msg"
)

var (
	imageSuffixes = map[string]struct{}{"jpeg": {}, "jpg": {}, "png": {}, "gif": {}, "tif": {}, "bmp": {}, "dwg": {}}
	audioSuffixes = map[string]struct{}{"mp3": {}, "wma": {}, "wav": {}, "mid": {}, "ape": {}, "flac": {}}
	mediaSuffixes = map[string]struct{}{"rmvb": {}, "flv": {}, "mp4": {}, "mpg": {}, "mpeg": {}, "avi": {}, "rm": {}, "mov": {}, "wmv": {}, "webm": {}}
)

type fileSignature struct {
	prefix []byte
	suffix string
}

// The legacy compound-document markers cannot distinguish every application.
// Preserve the public suffix mapping for these ambiguous signatures.
var fileSignatures = decodeFileSignatures(map[string]string{
	"00000020667479706d70":         "mp4",
	"000001ba210001000180":         "mpg",
	"04000000010000001300":         "mxp",
	"1a45dfa3a34286810142":         "webm",
	"1f8b08":                       "gz",
	"2142444e":                     "pst",
	"235468697320636f6e66":         "ini",
	"252150532d41646f6265":         "ps",
	"255044462d":                   "pdf",
	"2e524d46000000120001":         "rmvb",
	"2e7261fd":                     "ram",
	"3026b2758e66cf11a6d9":         "wmv",
	"38425053000100000000":         "psd",
	"3c21444f435459504520":         "html",
	"3c21646f637479706520":         "htm",
	"3c25402070616765206c":         "jsp",
	"3c3f786d6c2076657273":         "xml",
	"3c68746d6c3e":                 "html",
	"406563686f206f66660d":         "bat",
	"41433130313500000000":         "dwg",
	"424d":                         "bmp",
	"424d8240090000000000":         "bmp",
	"424d8e1b030000000000":         "bmp",
	"464c5601050000000900":         "flv",
	"46726f6d3a203d3f6762":         "eml",
	"474946383761":                 "gif",
	"474946383961":                 "gif",
	"48544d4c207b0d0a0942":         "css",
	"49443303000000002176":         "mp3",
	"49492a00":                     "tif",
	"494e5345525420494e54":         "sql",
	"49545346030000006000":         "chm",
	"4d4d002a":                     "tif",
	"4d546864000000060001":         "mid",
	"4d5a9000030000000400":         "exe",
	"4d616e69666573742d56":         "mf",
	"504b03040a0000000000":         "jar",
	"504b0304140000000800":         "zip",
	"504b0304140006000800":         "docx",
	"504b030414000600080000002100": "xlsx",
	"526172211a0700cf9073":         "rar",
	"5374616e64617264204a":         "mdb",
	"6431303a637265617465":         "torrent",
	"696b2e71623d696b2e71":         "js",
	"6c6f67346a2e726f6f74":         "properties",
	"6d6f6f76":                     "mov",
	"7061636b616765207765":         "java",
	"7b5c727466315c616e73":         "rtf",
	"89504e470d0a1a0a":             "png",
	"ac9ebd8f":                     "qdf",
	"cafebabe0000002e0041":         "class",
	"cfad12fec5fd746f":             "dbx",
	"d0cf11e0":                     "xls",
	"d0cf11e0a1b11ae10000":         "wps",
	"e3828596":                     "pwl",
	"ff575043":                     "wpd",
	"ffd8ff":                       "jpg",
})

func decodeFileSignatures(signatures map[string]string) []fileSignature {
	result := make([]fileSignature, 0, len(signatures))
	for signature, suffix := range signatures {
		prefix, err := hex.DecodeString(signature)
		if err != nil {
			panic(err) // The signatures come from the static table above.
		}
		result = append(result, fileSignature{prefix: prefix, suffix: suffix})
	}
	slices.SortFunc(result, func(a, b fileSignature) int {
		return len(b.prefix) - len(a.prefix)
	})
	return result
}

// DetectFileExt returns the longest matching known file signature.
func DetectFileExt(data []byte) string {
	const riffFormOffset = 8 // The RIFF tag and size each take four bytes.
	const riffFormLength = 4
	if bytes.HasPrefix(data, []byte("RIFF")) {
		if len(data) < riffFormOffset+riffFormLength {
			return ""
		}
		switch string(data[riffFormOffset : riffFormOffset+riffFormLength]) {
		case "WAVE":
			return "wav"
		case "AVI ":
			return "avi"
		default:
			return ""
		}
	}
	for _, signature := range fileSignatures {
		if bytes.HasPrefix(data, signature.prefix) {
			return signature.suffix
		}
	}
	return ""
}

// FileTypeByExt maps a file extension to its message body type.
func FileTypeByExt(suffix string) pb_msg.MsgType {
	suffix = strings.TrimPrefix(strings.ToLower(suffix), ".")
	if _, ok := imageSuffixes[suffix]; ok {
		return pb_msg.MsgType_MSG_TYPE_IMAGE
	}
	if _, ok := audioSuffixes[suffix]; ok {
		return pb_msg.MsgType_MSG_TYPE_VOICE
	}
	if _, ok := mediaSuffixes[suffix]; ok {
		return pb_msg.MsgType_MSG_TYPE_VIDEO
	}
	return pb_msg.MsgType_MSG_TYPE_FILE
}
