package assetplane

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

const (
	berTagInteger     byte = 0x02
	berTagOctetString byte = 0x04
	berTagNull        byte = 0x05
	berTagBoolean     byte = 0x01
	berTagEnumerated  byte = 0x0a
	berTagSequence    byte = 0x30
	berTagSet         byte = 0x31
)

func berLength(n int) []byte {
	if n < 0 {
		n = 0
	}
	if n < 128 {
		return []byte{byte(n)}
	}
	var tmp [8]byte
	i := len(tmp)
	for n > 0 {
		i--
		tmp[i] = byte(n)
		n >>= 8
	}
	out := make([]byte, 1+len(tmp)-i)
	out[0] = 0x80 | byte(len(tmp)-i)
	copy(out[1:], tmp[i:])
	return out
}

func berTLV(tag byte, value []byte) []byte {
	out := make([]byte, 0, 1+len(berLength(len(value)))+len(value))
	out = append(out, tag)
	out = append(out, berLength(len(value))...)
	out = append(out, value...)
	return out
}

func berConcat(parts ...[]byte) []byte {
	total := 0
	for _, part := range parts {
		total += len(part)
	}
	out := make([]byte, 0, total)
	for _, part := range parts {
		out = append(out, part...)
	}
	return out
}

func berInt(n int) []byte {
	if n == 0 {
		return berTLV(berTagInteger, []byte{0})
	}
	var tmp [9]byte
	i := len(tmp)
	for v := n; v > 0; v >>= 8 {
		i--
		tmp[i] = byte(v)
	}
	if tmp[i]&0x80 != 0 {
		i--
		tmp[i] = 0
	}
	return berTLV(berTagInteger, tmp[i:])
}

func berEnum(n int) []byte {
	if n == 0 {
		return berTLV(berTagEnumerated, []byte{0})
	}
	var tmp [8]byte
	i := len(tmp)
	for v := n; v > 0; v >>= 8 {
		i--
		tmp[i] = byte(v)
	}
	if tmp[i]&0x80 != 0 {
		i--
		tmp[i] = 0
	}
	return berTLV(berTagEnumerated, tmp[i:])
}

func berBool(v bool) []byte {
	if v {
		return berTLV(berTagBoolean, []byte{0xff})
	}
	return berTLV(berTagBoolean, []byte{0})
}

func berOctet(s string) []byte {
	return berTLV(berTagOctetString, []byte(s))
}

func berBytes(b []byte) []byte {
	return berTLV(berTagOctetString, b)
}

func berSeq(parts ...[]byte) []byte {
	return berTLV(berTagSequence, berConcat(parts...))
}

func berSet(parts ...[]byte) []byte {
	return berTLV(berTagSet, berConcat(parts...))
}

func readBER(rd *bufio.Reader) (byte, []byte, error) {
	tag, err := rd.ReadByte()
	if err != nil {
		return 0, nil, err
	}
	first, err := rd.ReadByte()
	if err != nil {
		return 0, nil, err
	}
	length := 0
	if first&0x80 == 0 {
		length = int(first)
	} else {
		count := int(first & 0x7f)
		if count == 0 || count > 4 {
			return 0, nil, errors.New("ldap: unsupported BER length")
		}
		for i := 0; i < count; i++ {
			b, err := rd.ReadByte()
			if err != nil {
				return 0, nil, err
			}
			length = length<<8 | int(b)
		}
	}
	if length < 0 || length > 32<<20 {
		return 0, nil, fmt.Errorf("ldap: BER frame too large: %d", length)
	}
	value := make([]byte, length)
	if _, err := io.ReadFull(rd, value); err != nil {
		return 0, nil, err
	}
	return tag, value, nil
}

func berNext(in []byte) (tag byte, value, rest []byte, err error) {
	if len(in) < 2 {
		return 0, nil, nil, io.ErrUnexpectedEOF
	}
	tag = in[0]
	first := in[1]
	offset := 2
	length := 0
	if first&0x80 == 0 {
		length = int(first)
	} else {
		count := int(first & 0x7f)
		if count == 0 || count > 4 || len(in) < 2+count {
			return 0, nil, nil, errors.New("ldap: malformed BER length")
		}
		for i := 0; i < count; i++ {
			length = length<<8 | int(in[2+i])
		}
		offset += count
	}
	if length < 0 || offset+length > len(in) {
		return 0, nil, nil, io.ErrUnexpectedEOF
	}
	return tag, in[offset : offset+length], in[offset+length:], nil
}

func berDecodeInt(tag byte, value []byte) (int64, error) {
	if tag != berTagInteger && tag != berTagEnumerated {
		return 0, fmt.Errorf("ldap: expected integer tag, got 0x%02x", tag)
	}
	if len(value) == 0 || len(value) > 8 {
		return 0, errors.New("ldap: invalid integer")
	}
	var out int64
	if value[0]&0x80 != 0 {
		out = -1
	}
	for _, b := range value {
		out = out<<8 | int64(b)
	}
	return out, nil
}

func berDecodeBool(value []byte) bool {
	return len(value) > 0 && value[0] != 0
}

func beUint32(b []byte) uint32 { return binary.BigEndian.Uint32(b) }
