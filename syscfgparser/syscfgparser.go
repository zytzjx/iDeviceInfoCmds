package syscfgparser

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

const (
	DefaultSize = 131072
	MaxSize     = 8192

	sysCfgHeaderSize = 24
	sysCfgKeySize    = 20
	sysCfgValueSize  = 16
)

var (
	ErrBadFormat    = errors.New("syscfg header magic value incorrect")
	ErrFileTooLarge = errors.New("syscfg header size exceeds buffer length")
	ErrFileInvalid  = errors.New("syscfg file invalid")
)

type SysCfg struct{}

type header struct {
	entryLen uint32
	size     uint32
	version  uint32
	ending   uint32
	nkeys    uint32
}

type jumboKey struct {
	name   [4]byte
	size   uint32
	offset uint32
	rsvd   uint32
}

func New() *SysCfg {
	return &SysCfg{}
}

func Parse(buf []byte) (map[string]string, error) {
	data := make(map[string]string)
	if err := New().Parser(buf, data); err != nil {
		return nil, err
	}
	return data, nil
}

func (s *SysCfg) Parser(buf []byte, data map[string]string) error {
	if data == nil {
		return errors.New("syscfg output map is nil")
	}
	if len(buf) < sysCfgHeaderSize {
		return ErrBadFormat
	}
	if string(buf[:4]) != "gfCS" {
		return ErrBadFormat
	}

	hdr := parseHeader(buf)
	if hdr.size > uint32(len(buf)) {
		return fmt.Errorf("%w: header declares %d bytes, buffer has %d bytes", ErrFileTooLarge, hdr.size, len(buf))
	}

	entriesSize := uint64(hdr.nkeys) * sysCfgKeySize
	if entriesSize+sysCfgHeaderSize > uint64(hdr.size) {
		return fmt.Errorf("%w: header declares %d entries, does not fit in %d bytes", ErrFileInvalid, hdr.nkeys, hdr.size)
	}

	for idx := uint32(0); idx < hdr.nkeys; idx++ {
		entryOffset := sysCfgHeaderSize + int(idx)*sysCfgKeySize
		entry := buf[entryOffset : entryOffset+sysCfgKeySize]

		if string(entry[:4]) != "BTNC" {
			name := flip4(entry[:4])
			parseSysCfgEntry(name, entry[4:4+sysCfgValueSize], data)
			continue
		}

		jumbo := parseJumboKey(entry[4:])
		name := flip4(jumbo.name[:])
		if jumbo.offset > hdr.size || jumbo.offset+jumbo.size > hdr.size || jumbo.offset+jumbo.size < jumbo.offset {
			return fmt.Errorf("%w: syscfg jumbo key %q does not fit in %d bytes (%d+%d)", ErrFileInvalid, name, hdr.size, jumbo.offset, jumbo.size)
		}

		value := buf[jumbo.offset : jumbo.offset+jumbo.size]
		parseSysCfgEntry(name, value, data)
	}

	return nil
}

func parseHeader(buf []byte) header {
	return header{
		entryLen: binary.LittleEndian.Uint32(buf[4:8]),
		size:     binary.LittleEndian.Uint32(buf[8:12]),
		version:  binary.LittleEndian.Uint32(buf[12:16]),
		ending:   binary.LittleEndian.Uint32(buf[16:20]),
		nkeys:    binary.LittleEndian.Uint32(buf[20:24]),
	}
}

func parseJumboKey(buf []byte) jumboKey {
	var key jumboKey
	copy(key.name[:], buf[:4])
	key.size = binary.LittleEndian.Uint32(buf[4:8])
	key.offset = binary.LittleEndian.Uint32(buf[8:12])
	key.rsvd = binary.LittleEndian.Uint32(buf[12:16])
	return key
}

func flip4(in []byte) string {
	return string([]byte{in[3], in[2], in[1], in[0]})
}

func parseSysCfgEntry(tag string, value []byte, data map[string]string) {
	switch tag {
	case "MLB#":
		data["ORG.MLBSerialNumber"] = sysCfgString(value)
	case "WMac":
		data["ORG.WiFiAddress"] = macAddress(value)
	case "BMac":
		data["ORG.BluetoothAddress"] = macAddress(value)
	case "MEac":
		data["ORG.EthernetAddress"] = macAddress(value)
	case "RMd#":
		data["ORG.ANumber"] = sysCfgString(value)
	case "SrNm":
		data["ORG.SerialNumber"] = sysCfgString(value)
	case "Mod#":
		data["ORG.ModelNumber"] = sysCfgString(value)
	case "Regn":
		data["ORG.RegionInfo"] = sysCfgString(value)
	case "BCMS":
		data["ORG.BackCameraSerialNumber"] = sysCfgString(value)
	case "BCMB":
		data["ORG.BCMB"] = sysCfgString(value)
	case "FCMS":
		data["ORG.FrontCameraSerialNumber"] = sysCfgString(value)
	case "Batt":
		data["ORG.BatterySerialNumber"] = sysCfgString(value)
	case "LCM#":
		data["ORG.LCDSerialNumber"] = sysCfgString(value)
	case "MtSN":
		data["ORG.MtSN"] = sysCfgString(value)
	case "MdlC":
		data["ORG.MdlC"] = sysCfgString(value)
	case "FCMB":
		data["ORG.FCMB"] = sysCfgString(value)
	case "NvSn":
		data["ORG.NvSn"] = sysCfgString(value)
	case "NSrN":
		data["ORG.FingerPrintSerialNumber"] = fingerPrintSerialNumber(value)
	}
}

func sysCfgString(value []byte) string {
	return strings.TrimRight(string(value), "\x00")
}

func macAddress(value []byte) string {
	if len(value) < 6 {
		return ""
	}
	return fmt.Sprintf("%02X:%02X:%02X:%02X:%02X:%02X", value[0], value[1], value[2], value[3], value[4], value[5])
}

func fingerPrintSerialNumber(value []byte) string {
	if len(value) >= 20 {
		return uint32BlocksHex(value[4:20])
	}
	if len(value) == 16 {
		return uint32BlocksHex(value)
	}
	return strings.ToUpper(hex.EncodeToString(value))
}

func uint32BlocksHex(value []byte) string {
	if len(value) < 16 {
		return strings.ToUpper(hex.EncodeToString(value))
	}
	converted := make([]byte, 16)
	for offset := 0; offset < 16; offset += 4 {
		binary.BigEndian.PutUint32(converted[offset:offset+4], binary.LittleEndian.Uint32(value[offset:offset+4]))
	}
	return strings.ToUpper(hex.EncodeToString(converted))
}
