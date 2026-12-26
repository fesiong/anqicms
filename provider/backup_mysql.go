package provider

import (
	"fmt"
	"io"
	"reflect"
	"regexp"
	"strings"

	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/library/dialect"
)

// mysqlBackupDumper is the pre-dual-engine backup implementation moved out of
// backup.go. The generated dump format (DROP TABLE ...; CREATE TABLE ...;
// INSERT INTO `t`(...) VALUES ...;) is kept byte-for-byte compatible so old
// backups still restore and new MySQL backups keep working with older builds.
type mysqlBackupDumper struct {
	bs *BackupStatus
}

func (d *mysqlBackupDumper) DumpSchema(tableName string, writer io.Writer) error {
	db := d.bs.w.DB
	q := dialect.Of(db)
	quote := q.QuoteIdent
	var name, data string
	err := db.Raw(fmt.Sprintf("SHOW CREATE TABLE %s", quote(tableName))).Row().Scan(&name, &data)
	if err != nil {
		return err
	}

	// 移除 CHARACTER SET utf8mb4 COLLATE utf8mb4_latvian_ci NOT NULL DEFAULT '',
	// 移除 DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;
	re, _ := regexp.Compile(` COLLATE utf8([a-z0-9_]+)(\s|,)`)
	data = re.ReplaceAllStringFunc(data, func(s string) string {
		if strings.HasSuffix(s, " ") {
			return " "
		}
		return ","
	})
	re, _ = regexp.Compile(` COLLATE=utf8([a-z0-9_]+)(\s|;)?`)
	data = re.ReplaceAllStringFunc(data, func(s string) string {
		if strings.HasSuffix(s, " ") {
			return " "
		}
		return ";"
	})
	if !strings.HasSuffix(data, ";") {
		data += ";"
	}
	_, err = io.WriteString(writer, fmt.Sprintf("DROP TABLE IF EXISTS %s;\n", quote(tableName)))
	if err != nil {
		return err
	}
	data = data + "\n\n"
	_, err = io.WriteString(writer, data)
	return err
}

func (d *mysqlBackupDumper) DumpRows(table string, writer io.Writer) (err error) {
	bs := d.bs
	db := bs.w.DB

	cursor, err := db.Raw(fmt.Sprintf("SELECT * FROM %s", dialect.Of(db).QuoteIdent(table))).Rows()
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := cursor.Close(); err == nil {
			err = closeErr
		}
	}()
	colTypes, err := cursor.ColumnTypes()
	if err != nil {
		return err
	}
	cols, err := cursor.Columns()
	if err != nil {
		return err
	}
	destColNames := db.Statement.Quote(cols)
	stmtSize := 0
	chunkBytes := 0
	rows := make([]string, 0, 256)
	inserts := make([]string, 0, 256)
	for cursor.Next() {
		var dest map[string]interface{}
		err = db.ScanRows(cursor, &dest)
		if err != nil {
			return err
		}
		values := make([]string, 0, 16)
		for i, c := range cols {
			v, ok := dest[c]
			if !ok || v == nil {
				values = append(values, "NULL")
			} else {
				str := fmt.Sprint(v)
				switch reflect.TypeOf(v).Kind() {
				case reflect.Int16, reflect.Int8, reflect.Int32, reflect.Int64, reflect.Int, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Float32, reflect.Float64:
					values = append(values, str)
				case reflect.String:
					values = append(values, fmt.Sprintf("'%s'", library.EscapeString(str)))
				default:
					colType := colTypes[i]
					if strings.Contains(colType.DatabaseTypeName(), "DATE") || strings.Contains(colType.DatabaseTypeName(), "TIME") {
						str = str[0:strings.Index(str, " +")]
					}
					values = append(values, fmt.Sprintf("'%s'", str))
				}
			}
		}

		r := "(" + strings.Join(values, ",") + ")"
		rows = append(rows, r)

		stmtSize += len(r)
		chunkBytes += len(r)

		if stmtSize >= MaxStmtSize {
			insertOne := fmt.Sprintf("INSERT INTO %s%s VALUES\n%s", dialect.Of(db).QuoteIdent(table), destColNames, strings.Join(rows, ",\n"))
			inserts = append(inserts, insertOne)
			rows = rows[:0]
			stmtSize = 0
		}

		if (chunkBytes / 1024 / 1024) >= ChunkSizeInMB {
			query := strings.Join(inserts, ";\n") + ";\n"
			_, err = io.WriteString(writer, query)
			if err != nil {
				return err
			}
			inserts = inserts[:0]
			chunkBytes = 0
		}
	}
	if err = cursor.Err(); err != nil {
		return err
	}
	if chunkBytes > 0 {
		if len(rows) > 0 {
			insertOne := fmt.Sprintf("INSERT INTO %s%s VALUES\n%s", dialect.Of(db).QuoteIdent(table), destColNames, strings.Join(rows, ",\n"))
			inserts = append(inserts, insertOne)
		}

		query := strings.Join(inserts, ";\n") + ";\n"
		_, err = io.WriteString(writer, query)
	}
	return err
}

func (d *mysqlBackupDumper) Truncate(table string) error {
	db := d.bs.w.DB
	return db.Exec("TRUNCATE " + dialect.Of(db).QuoteIdent(table)).Error
}

func (d *mysqlBackupDumper) RestoreSQL(r io.Reader, size int64) error {
	bs := d.bs
	tableRe := regexp.MustCompile("`(.+?)`")
	return bs.restoreSQLStream(r, size, func(stmt, firstLine string) error {
		if strings.HasPrefix(stmt, "DROP TABLE") {
			if match := tableRe.FindStringSubmatch(stmt); len(match) == 2 {
				bs.setMessage(bs.w.Tr("RestoringData%s", match[1]))
			}
		}
		// 跳过 logs 表；单条语句错误沿用既有行为（忽略继续）。
		if !strings.Contains(firstLine, "_logs`") {
			bs.w.DB.Exec(stmt)
		}
		return nil
	})
}
