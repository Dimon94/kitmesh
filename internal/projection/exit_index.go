package projection

import (
	"bytes"
	"errors"
	"os"
	"strings"

	"encoding/json/jsontext"
)

type exitIndexCut struct {
	before, after []byte
	path, digest  string
	row           []byte
	position      int
}

// exitIndexRow 保留剩余行的编码、分隔和空白。CLI 只额外删除使 JSON 合法所需的一枚逗号。
func exitIndexRow(disk indexDisk, mode, path string) (exitIndexCut, error) {
	if _, found := disk.rows[path]; !found {
		return exitIndexCut{path: disk.file, before: disk.data}, nil
	}
	locateErr := blocked(disk.file, "无法定位待撤索引行。请核对原表后重新选择。")
	data := disk.data
	var start, end, comma, position int
	comma = -1
	if mode != cliMode {
		start = bytes.IndexByte(data, '\n') + 1
		for line := range bytes.SplitAfterSeq(data[start:], []byte("\n")) {
			if bytes.HasSuffix(bytes.TrimRight(line, "\r\n"), []byte("\t"+path)) {
				end = start + len(line)
				position = bytes.Count(data[:start], []byte("\n")) + 1
				break
			}
			start += len(line)
		}
	} else {
		bom := len(data) - len(bytes.TrimPrefix(data, []byte("\ufeff")))
		dec := jsontext.NewDecoder(bytes.NewReader(data[bom:]))
		_, err := dec.ReadToken()
		previous := int(dec.InputOffset()) + bom
		if err != nil {
			return exitIndexCut{}, locateErr
		}
		rows, err := parsedRows(&disk, mode)
		if err != nil {
			return exitIndexCut{}, err
		}
		for i, row := range rows {
			value, err := dec.ReadValue()
			if err != nil {
				return exitIndexCut{}, locateErr
			}
			end = int(dec.InputOffset()) + bom
			start = end - len(value)
			if row.Path == path {
				position = i + 1
				if i > 0 {
					comma = previous + bytes.IndexByte(data[previous:start], ',')
				} else if i+1 < len(rows) {
					comma = end + bytes.IndexByte(data[end:], ',')
				}
				break
			}
			previous = end
		}
	}
	if end <= start {
		return exitIndexCut{}, locateErr
	}
	var after []byte
	switch {
	case comma < 0:
		after = append(bytes.Clone(data[:start]), data[end:]...)
	case comma < start:
		after = append(bytes.Clone(data[:comma]), data[comma+1:start]...)
		after = append(after, data[end:]...)
	default:
		after = append(bytes.Clone(data[:start]), data[end:comma]...)
		after = append(after, data[comma+1:]...)
	}
	return exitIndexCut{before: data, after: after, path: disk.file, digest: bodyHash(data[start:end]), row: data[start:end], position: position}, nil
}

func readExitIndex(path, mode string) (indexDisk, error) {
	disk := indexDisk{file: path, rows: make(map[string]indexRow)}
	data, err := readRegular(disk.file)
	if errors.Is(err, os.ErrNotExist) {
		return disk, nil
	}
	if err != nil {
		return disk, err
	}
	disk.data = data
	if err := decodeRows(&disk, mode); err != nil {
		return disk, blocked(disk.file, "索引中有无效或重复的行。请保留原表，修复格式或重复行后重新选择。")
	}
	return disk, nil
}

func exitIndexFingerprint(cuts []exitIndexCut) string {
	var parts []string
	for _, cut := range cuts {
		if cut.digest != "" {
			parts = append(parts, cut.path, cut.digest)
		}
	}
	return strings.Join(parts, "\x00")
}
