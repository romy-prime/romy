// Package sqlite is a deliberately small SQLite binding for Romy's embedded
// stores. It uses the system SQLite library (including FTS5) and avoids pulling
// a second database engine into the Gentoo dependency graph.
package sqlite

/*
#cgo LDFLAGS: -lsqlite3
#include <sqlite3.h>
#include <stdlib.h>

static int romy_bind_text(sqlite3_stmt *stmt, int index, const char *value, int length) {
    return sqlite3_bind_text(stmt, index, value, length, SQLITE_TRANSIENT);
}
static int romy_bind_blob(sqlite3_stmt *stmt, int index, const void *value, int length) {
    return sqlite3_bind_blob(stmt, index, value, length, SQLITE_TRANSIENT);
}
*/
import "C"

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"unsafe"
)

type DB struct{ handle *C.sqlite3 }

type Row []any

func Open(path string) (*DB, error) {
	if path == "" {
		return nil, errors.New("SQLite database path is required")
	}
	if path != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, fmt.Errorf("create SQLite directory: %w", err)
		}
	}
	cpath := C.CString(path)
	defer C.free(unsafe.Pointer(cpath))
	var handle *C.sqlite3
	rc := C.sqlite3_open_v2(cpath, &handle, C.SQLITE_OPEN_READWRITE|C.SQLITE_OPEN_CREATE|C.SQLITE_OPEN_FULLMUTEX, nil)
	if rc != C.SQLITE_OK {
		message := "unknown SQLite error"
		if handle != nil {
			message = C.GoString(C.sqlite3_errmsg(handle))
			C.sqlite3_close_v2(handle)
		}
		return nil, fmt.Errorf("open SQLite database: %s", message)
	}
	db := &DB{handle: handle}
	if err := db.Exec("PRAGMA foreign_keys = ON"); err != nil {
		db.Close()
		return nil, err
	}
	if err := db.Exec("PRAGMA journal_mode = WAL"); err != nil {
		db.Close()
		return nil, err
	}
	if err := db.Exec("PRAGMA synchronous = NORMAL"); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func (db *DB) Close() error {
	if db == nil || db.handle == nil {
		return nil
	}
	rc := C.sqlite3_close_v2(db.handle)
	if rc != C.SQLITE_OK {
		return fmt.Errorf("close SQLite database: %s", C.GoString(C.sqlite3_errmsg(db.handle)))
	}
	db.handle = nil
	return nil
}

func (db *DB) Err() error {
	if db == nil || db.handle == nil {
		return errors.New("SQLite database is closed")
	}
	return nil
}

func (db *DB) Exec(query string, args ...any) error {
	stmt, err := db.prepare(query, args...)
	if err != nil {
		return err
	}
	defer C.sqlite3_finalize(stmt)
	rc := C.sqlite3_step(stmt)
	if rc != C.SQLITE_DONE && rc != C.SQLITE_ROW {
		return db.err("execute SQL", rc)
	}
	for rc == C.SQLITE_ROW {
		rc = C.sqlite3_step(stmt)
	}
	if rc != C.SQLITE_DONE {
		return db.err("execute SQL", rc)
	}
	return nil
}

func (db *DB) Query(query string, args ...any) ([]Row, error) {
	stmt, err := db.prepare(query, args...)
	if err != nil {
		return nil, err
	}
	defer C.sqlite3_finalize(stmt)
	cols := int(C.sqlite3_column_count(stmt))
	rows := make([]Row, 0)
	for {
		rc := C.sqlite3_step(stmt)
		if rc == C.SQLITE_DONE {
			break
		}
		if rc != C.SQLITE_ROW {
			return nil, db.err("query SQL", rc)
		}
		row := make(Row, cols)
		for i := 0; i < cols; i++ {
			switch C.sqlite3_column_type(stmt, C.int(i)) {
			case C.SQLITE_INTEGER:
				row[i] = int64(C.sqlite3_column_int64(stmt, C.int(i)))
			case C.SQLITE_FLOAT:
				row[i] = float64(C.sqlite3_column_double(stmt, C.int(i)))
			case C.SQLITE_TEXT:
				p := C.sqlite3_column_text(stmt, C.int(i))
				n := C.sqlite3_column_bytes(stmt, C.int(i))
				row[i] = C.GoStringN((*C.char)(unsafe.Pointer(p)), n)
			case C.SQLITE_BLOB:
				p := C.sqlite3_column_blob(stmt, C.int(i))
				n := C.sqlite3_column_bytes(stmt, C.int(i))
				b := C.GoBytes(p, n)
				row[i] = b
			default:
				row[i] = nil
			}
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func (db *DB) prepare(query string, args ...any) (*C.sqlite3_stmt, error) {
	if err := db.Err(); err != nil {
		return nil, err
	}
	cquery := C.CString(query)
	defer C.free(unsafe.Pointer(cquery))
	var stmt *C.sqlite3_stmt
	rc := C.sqlite3_prepare_v2(db.handle, cquery, -1, &stmt, nil)
	if rc != C.SQLITE_OK {
		return nil, db.err("prepare SQL", rc)
	}
	for i, arg := range args {
		idx := C.int(i + 1)
		switch v := arg.(type) {
		case nil:
			rc = C.sqlite3_bind_null(stmt, idx)
		case string:
			cv := C.CString(v)
			rc = C.romy_bind_text(stmt, idx, cv, C.int(len(v)))
			C.free(unsafe.Pointer(cv))
		case []byte:
			if len(v) == 0 {
				rc = C.sqlite3_bind_zeroblob(stmt, idx, 0)
			} else {
				cv := C.CBytes(v)
				rc = C.romy_bind_blob(stmt, idx, cv, C.int(len(v)))
				C.free(cv)
			}
		case int:
			rc = C.sqlite3_bind_int64(stmt, idx, C.sqlite3_int64(v))
		case int64:
			rc = C.sqlite3_bind_int64(stmt, idx, C.sqlite3_int64(v))
		case float64:
			rc = C.sqlite3_bind_double(stmt, idx, C.double(v))
		case bool:
			iv := 0
			if v {
				iv = 1
			}
			rc = C.sqlite3_bind_int(stmt, idx, C.int(iv))
		default:
			C.sqlite3_finalize(stmt)
			return nil, fmt.Errorf("unsupported SQLite parameter type %T", arg)
		}
		if rc != C.SQLITE_OK {
			C.sqlite3_finalize(stmt)
			return nil, db.err("bind SQL parameter", rc)
		}
	}
	runtime.KeepAlive(args)
	return stmt, nil
}

func (db *DB) err(action string, rc C.int) error {
	if db == nil || db.handle == nil {
		return fmt.Errorf("%s: SQLite error code %d", action, int(rc))
	}
	return fmt.Errorf("%s: %s (code %d)", action, C.GoString(C.sqlite3_errmsg(db.handle)), int(rc))
}
