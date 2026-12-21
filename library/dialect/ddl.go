package dialect

import (
	"strings"

	"gorm.io/gorm"
)

// AddColumnIfMissingMySQL adds a column when it is absent. mysqlColDef is a
// MySQL-style column definition such as "int(10) unsigned not null default 0";
// on PostgreSQL it is translated via TranslateMySQLType before being used.
// Keeping the MySQL spelling in call sites means the MySQL DDL stays
// byte-for-byte unchanged (R1).
func AddColumnIfMissingMySQL(db *gorm.DB, table, column, mysqlColDef string) error {
	d := Of(db)
	exists, err := d.ColumnExists(db, table, column)
	if err != nil {
		return err
	}
	if exists {
		return nil
	}
	colDef := mysqlColDef
	if d.Kind() == Postgres {
		colDef = TranslateMySQLType(mysqlColDef)
	}
	return db.Exec("ALTER TABLE " + d.QuoteIdent(table) + " ADD COLUMN " + d.QuoteIdent(column) + " " + colDef).Error
}

// AddIndexIfMissing creates an index when it is absent. The DDL is generated
// per engine so callers never have to branch on the dialect:
//
//	MySQL: CREATE [UNIQUE] INDEX `name` ON `table` (`c1`, `c2`)
//	PG   : CREATE [UNIQUE] INDEX IF NOT EXISTS "name" ON "table" ("c1", "c2")
func AddIndexIfMissing(db *gorm.DB, table, index string, unique bool, columns ...string) error {
	d := Of(db)
	exists, err := d.IndexExists(db, table, index)
	if err != nil {
		return err
	}
	if exists {
		return nil
	}
	var b strings.Builder
	b.WriteString("CREATE ")
	if unique {
		b.WriteString("UNIQUE ")
	}
	b.WriteString("INDEX ")
	if d.Kind() == Postgres {
		b.WriteString("IF NOT EXISTS ")
	}
	b.WriteString(d.QuoteIdent(index))
	b.WriteString(" ON ")
	b.WriteString(d.QuoteIdent(table))
	b.WriteString(" (")
	for i, c := range columns {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(d.QuoteIdent(c))
	}
	b.WriteString(")")
	return db.Exec(b.String()).Error
}

// DropColumnIfMissing drops a column when it exists. MySQL 5.7 has no
// DROP COLUMN IF EXISTS, so the existence check is done through the dialect.
func DropColumnIfMissing(db *gorm.DB, table, column string) error {
	d := Of(db)
	exists, err := d.ColumnExists(db, table, column)
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}
	return db.Exec("ALTER TABLE " + d.QuoteIdent(table) + " DROP COLUMN " + d.QuoteIdent(column)).Error
}

// CreateTableIfMissingDialect executes mysqlDDL on MySQL or pgDDL on
// PostgreSQL only when table is absent. Callers supply both spellings; the
// MySQL one is meant to be byte-for-byte the historical statement (R1).
func CreateTableIfMissingDialect(db *gorm.DB, table, mysqlDDL, pgDDL string) error {
	exists, err := Of(db).TableExists(db, table)
	if err != nil {
		return err
	}
	if exists {
		return nil
	}
	ddl := mysqlDDL
	if Of(db).Kind() == Postgres {
		ddl = pgDDL
	}
	return db.Exec(ddl).Error
}

// RebuildUniqueIndex ensures a unique index exists over columns, replacing an
// existing non-unique index with the same name when replace is true.
// It is a convenience wrapper used by metadata-heavy ensure* helpers.
func RebuildUniqueIndex(db *gorm.DB, table, index string, replace bool, columns ...string) error {
	d := Of(db)
	exists, err := d.IndexExists(db, table, index)
	if err != nil {
		return err
	}
	if exists {
		uniq, err := d.IndexIsUnique(db, table, index)
		if err != nil {
			return err
		}
		if uniq {
			return nil
		}
		if !replace {
			return nil
		}
		if err := DropIndex(db, table, index); err != nil {
			return err
		}
	}
	return AddIndexIfMissing(db, table, index, true, columns...)
}
