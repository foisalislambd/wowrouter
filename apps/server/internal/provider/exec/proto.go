package exec

import "encoding/binary"

const (
	wtVarint = 0
	wtLen    = 2
)

func encodeVarint(value uint64) []byte {
	var out []byte
	for value > 0x7f {
		out = append(out, byte(value&0x7f)|0x80)
		value >>= 7
	}
	return append(out, byte(value))
}

func encodeTag(field, wire int) []byte {
	return encodeVarint(uint64((field << 3) | wire))
}

func encodeBytes(field int, value []byte) []byte {
	out := encodeTag(field, wtLen)
	out = append(out, encodeVarint(uint64(len(value)))...)
	return append(out, value...)
}

func encodeString(field int, value string) []byte {
	return encodeBytes(field, []byte(value))
}

func encodeMessage(field int, parts ...[]byte) []byte {
	var inner []byte
	for _, part := range parts {
		inner = append(inner, part...)
	}
	return encodeBytes(field, inner)
}

func encodeVarintField(field int, value uint64) []byte {
	return append(encodeTag(field, wtVarint), encodeVarint(value)...)
}

func wrapConnect(payload []byte) []byte {
	frame := make([]byte, 5+len(payload))
	binary.BigEndian.PutUint32(frame[1:5], uint32(len(payload)))
	copy(frame[5:], payload)
	return frame
}

type protoField struct {
	num  int
	wire int
	u    uint64
	b    []byte
}

func decodeFields(buf []byte) []protoField {
	var out []protoField
	i := 0
	for i < len(buf) {
		tag, n := decodeVarintAt(buf, i)
		if n == 0 {
			return out
		}
		i = n
		field := int(tag >> 3)
		wire := int(tag & 7)
		switch wire {
		case wtVarint:
			v, n := decodeVarintAt(buf, i)
			if n == 0 {
				return out
			}
			out = append(out, protoField{num: field, wire: wire, u: v})
			i = n
		case wtLen:
			length, n := decodeVarintAt(buf, i)
			if n == 0 || n+int(length) > len(buf) {
				return out
			}
			out = append(out, protoField{num: field, wire: wire, b: buf[n : n+int(length)]})
			i = n + int(length)
		case 1:
			if i+8 > len(buf) {
				return out
			}
			i += 8
		case 5:
			if i+4 > len(buf) {
				return out
			}
			i += 4
		default:
			return out
		}
	}
	return out
}

func decodeVarintAt(buf []byte, offset int) (uint64, int) {
	var result uint64
	var shift uint
	pos := offset
	for pos < len(buf) && shift < 64 {
		b := buf[pos]
		pos++
		result |= uint64(b&0x7f) << shift
		if b&0x80 == 0 {
			return result, pos
		}
		shift += 7
	}
	return 0, 0
}

func connectPayloads(buf []byte) [][]byte {
	var out [][]byte
	for len(buf) >= 5 {
		flags := buf[0]
		length := int(binary.BigEndian.Uint32(buf[1:5]))
		if length < 0 || 5+length > len(buf) {
			return out
		}
		payload := buf[5 : 5+length]
		if flags&0x01 == 1 {
			if plain, err := gunzip(payload); err == nil {
				payload = plain
			}
		}
		out = append(out, payload)
		buf = buf[5+length:]
	}
	return out
}
