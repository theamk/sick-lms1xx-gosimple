package main

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

type ScanData struct {
	Meta          ScanDataMeta
	DIST1         ScanChannel
	RSSI1         ScanChannel
	OtherChannels []ScanChannel
}

type ScanDataMeta struct {
	CommandType            string
	Version                uint16
	DeviceNumber           uint16
	SerialNumber           uint32
	DeviceStatus           [2]uint8
	TelegramCounter        uint16
	ScanCounter            uint16
	TimeSinceStartupUS     uint32
	TransmissionTimeUS     uint32
	DigitalInputs          [2]uint8
	DigitalOutputs         [2]uint8
	ScanFrequencyHz        float32
	MeasurementFrequencyHz float32
	DeviceName             *string
	Timestamp              *ScanTimestamp
}

type ScanChannel struct {
	Content            string
	Bits               int
	ScaleFactor        float32
	ScaleOffset        float32
	StartAngleDegrees  float32
	AngularStepDegrees float32
	Data               []uint16
}

type ScanTimestamp struct {
	Year        uint16
	Month       uint8
	Day         uint8
	Hour        uint8
	Minute      uint8
	Second      uint8
	Microsecond uint32
}

func parseLMDscandata(telegram string) (*ScanData, error) {
	payload := strings.TrimSpace(telegram)
	payload = strings.TrimPrefix(payload, "\x02")
	payload = strings.TrimSuffix(payload, "\x03")
	parser := scanDataParser{fields: strings.Fields(payload)}
	commandType := parser.token("command type")
	command := parser.token("command")
	if (commandType != "sSN" && commandType != "sRA") || command != "LMDscandata" {
		return nil, fmt.Errorf("expected sSN or sRA LMDscandata telegram")
	}

	scan := &ScanData{Meta: ScanDataMeta{CommandType: commandType}}
	meta := &scan.Meta
	meta.Version = uint16(parser.number("version", 16))
	meta.DeviceNumber = uint16(parser.number("device number", 16))
	meta.SerialNumber = uint32(parser.number("serial number", 32))
	for index := range meta.DeviceStatus {
		meta.DeviceStatus[index] = uint8(parser.number("device status", 8))
	}
	meta.TelegramCounter = uint16(parser.number("telegram counter", 16))
	meta.ScanCounter = uint16(parser.number("scan counter", 16))
	meta.TimeSinceStartupUS = uint32(parser.number("time since startup", 32))
	meta.TransmissionTimeUS = uint32(parser.number("transmission time", 32))
	for index := range meta.DigitalInputs {
		meta.DigitalInputs[index] = uint8(parser.number("digital input status", 8))
	}
	for index := range meta.DigitalOutputs {
		meta.DigitalOutputs[index] = uint8(parser.number("digital output status", 8))
	}
	parser.number("reserved header", 16)
	meta.ScanFrequencyHz = float32(parser.number("scan frequency", 32)) / 100
	meta.MeasurementFrequencyHz = float32(parser.number("measurement frequency", 32)) * 100
	encoders := parser.number("encoder count", 16)
	if parser.err != nil {
		return nil, parser.err
	}
	if encoders != 0 {
		return nil, fmt.Errorf("encoder data is not supported (count %d)", encoders)
	}

	channels := parser.channels(16)
	channels = append(channels, parser.channels(8)...)
	for _, channel := range channels {
		switch {
		case channel.Content == "DIST1" && scan.DIST1.Content == "":
			scan.DIST1 = channel
		case channel.Content == "RSSI1" && scan.RSSI1.Content == "":
			scan.RSSI1 = channel
		default:
			scan.OtherChannels = append(scan.OtherChannels, channel)
		}
	}
	parser.number("reserved after channels", 16)
	if parser.present("device name") {
		length := int(parser.number("device name length", 16))
		name := ""
		if length > 0 {
			name = parser.token("device name")
		}
		if parser.err == nil && len(name) != length {
			parser.err = fmt.Errorf("device name length is %d, expected %d", len(name), length)
		}
		meta.DeviceName = &name
	}
	parser.number("reserved after name", 16)
	if parser.present("timestamp") {
		meta.Timestamp = &ScanTimestamp{
			Year:        uint16(parser.number("year", 16)),
			Month:       uint8(parser.number("month", 8)),
			Day:         uint8(parser.number("day", 8)),
			Hour:        uint8(parser.number("hour", 8)),
			Minute:      uint8(parser.number("minute", 8)),
			Second:      uint8(parser.number("second", 8)),
			Microsecond: uint32(parser.number("microsecond", 32)),
		}
	}
	parser.number("reserved trailer", 16)
	if parser.err != nil {
		return nil, parser.err
	}
	if parser.index != len(parser.fields) {
		return nil, fmt.Errorf("unexpected trailing fields at field %d", parser.index+1)
	}
	return scan, nil
}

type scanDataParser struct {
	fields []string
	index  int
	err    error
}

func (parser *scanDataParser) token(name string) string {
	if parser.err != nil {
		return ""
	}
	if parser.index == len(parser.fields) {
		parser.err = fmt.Errorf("missing %s at field %d", name, parser.index+1)
		return ""
	}
	value := parser.fields[parser.index]
	parser.index++
	return value
}

func (parser *scanDataParser) number(name string, bits int) uint64 {
	token := parser.token(name)
	if parser.err != nil {
		return 0
	}
	value, err := strconv.ParseUint(token, 16, bits)
	if err != nil {
		parser.err = fmt.Errorf("invalid %s at field %d: %w", name, parser.index, err)
		return 0
	}
	return value
}

func (parser *scanDataParser) present(name string) bool {
	value := parser.number(name+" present", 16)
	if parser.err == nil && value > 1 {
		parser.err = fmt.Errorf("invalid %s presence flag: %X", name, value)
	}
	return value == 1
}

func (parser *scanDataParser) channels(bits int) []ScanChannel {
	count := int(parser.number(fmt.Sprintf("%d-bit channel count", bits), 16))
	if parser.err != nil {
		return nil
	}
	if count > (len(parser.fields)-parser.index)/6 {
		parser.err = fmt.Errorf("truncated %d-bit channel headers", bits)
		return nil
	}
	channels := make([]ScanChannel, 0, count)
	for index := 0; index < count; index++ {
		channel := ScanChannel{Content: parser.token("channel content"), Bits: bits}
		channel.ScaleFactor = math.Float32frombits(uint32(parser.number("scale factor", 32)))
		channel.ScaleOffset = math.Float32frombits(uint32(parser.number("scale offset", 32)))
		channel.StartAngleDegrees = float32(int32(parser.number("start angle", 32))) / 10000
		channel.AngularStepDegrees = float32(parser.number("angular step", 16)) / 10000
		amount := int(parser.number("data count", 16))
		if parser.err != nil {
			return nil
		}
		if amount > len(parser.fields)-parser.index {
			parser.err = fmt.Errorf("truncated channel %s: expected %d samples", channel.Content, amount)
			return nil
		}
		channel.Data = make([]uint16, amount)
		for sample := range channel.Data {
			channel.Data[sample] = uint16(parser.number("channel "+channel.Content+" sample", bits))
		}
		if parser.err != nil {
			return nil
		}
		channels = append(channels, channel)
	}
	return channels
}
