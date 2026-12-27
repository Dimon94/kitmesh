package projection

import (
	"errors"
	"unsafe"

	"github.com/ebitengine/purego"
)

type requestSQLite struct {
	open     func(string, *uintptr, int32, uintptr) int32
	close    func(uintptr) int32
	prepare  func(uintptr, string, int32, *uintptr, uintptr) int32
	finalize func(uintptr) int32
	step     func(uintptr) int32
	integer  func(uintptr, int32) int64
	blob     func(uintptr, int32) unsafe.Pointer
	size     func(uintptr, int32) int32
}

func readRequest(uri, guidance, indexPath string) (RequestEvidence, error) {
	var result RequestEvidence
	symbol, release, err := requestLibrary()
	if err != nil {
		return result, errors.New("无法使用系统 SQLite。请确认系统提供 SQLite 后重查。")
	}
	defer release()
	var db requestSQLite
	for name, target := range map[string]any{
		"sqlite3_open_v2": &db.open, "sqlite3_close": &db.close, "sqlite3_prepare_v2": &db.prepare,
		"sqlite3_finalize": &db.finalize, "sqlite3_step": &db.step, "sqlite3_column_int64": &db.integer,
		"sqlite3_column_blob": &db.blob, "sqlite3_column_bytes": &db.size,
	} {
		address, err := symbol(name)
		if err != nil {
			return result, errors.New("系统 SQLite 缺少读取接口。请核对系统后重查。")
		}
		purego.RegisterFunc(target, address)
	}

	const openReadOnlyURI = 0x01 | 0x40
	const sqliteRow, sqliteDone = 100, 101
	var connection, statement uintptr
	code := db.open(uri, &connection, openReadOnlyURI, 0)
	if connection != 0 {
		defer db.close(connection)
	}
	if code != 0 {
		return result, errors.New("无法打开所选记录。请核对所选文件和读取权限。")
	}
	const query = `SELECT request.idx, request.data, step.metadata
FROM gen_metadata AS request LEFT JOIN steps AS step USING (idx)
ORDER BY request.idx DESC`
	unsupported := errors.New("无法识别所选记录。请选择 Antigravity 原生会话数据库。")
	if db.prepare(connection, query, -1, &statement, 0) != 0 {
		return result, unsupported
	}
	defer db.finalize(statement)
	column := func(index int32) []byte {
		data := db.blob(statement, index)
		if data == nil {
			return nil
		}
		return unsafe.Slice((*byte)(data), db.size(statement, index))
	}

	for {
		switch db.step(statement) {
		case sqliteDone:
			return result, errors.New("记录缺少完整请求。请选择包含完整技能段的记录。")
		case sqliteRow:
			prompt, ok := requestPrompt(column(1))
			if !ok {
				continue
			}
			rule, index, complete := requestSignals(prompt, guidance, indexPath)
			if complete {
				return RequestEvidence{RequestIndex: db.integer(statement, 0), RequestedAt: requestTime(column(2)),
					RulePresent: rule, IndexStatus: index}, nil
			}
		default:
			return result, unsupported
		}
	}
}
