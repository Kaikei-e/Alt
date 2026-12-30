package alt_db

import "fmt"

const aiMaterialHostPattern = `^[a-z][a-z0-9+.-]*://(?:[^/?#@]*@)?([^/?#:]+)`

func aiMaterialHostMatchSQL(column string, paramIndex int) string {
	return fmt.Sprintf("substring(lower(%s) from '%s') = ANY($%d::text[])", column, aiMaterialHostPattern, paramIndex)
}

// aiMaterialArticleMatchSQL looks up only the given article, so filtering a short backlog never reads the whole table.
func aiMaterialArticleMatchSQL(idColumn string, paramIndex int) string {
	return fmt.Sprintf("(SELECT substring(lower(x.url) from '%s') FROM articles x WHERE x.id = %s) = ANY($%d::text[])", aiMaterialHostPattern, idColumn, paramIndex)
}

// Convert nil to an empty slice so pgx encodes '{}' instead of NULL.
func nonNilTextArray(hosts []string) []string {
	if hosts == nil {
		return []string{}
	}
	return hosts
}
