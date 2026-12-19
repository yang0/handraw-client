package store

// HasAssetFileReference errs on the side of retaining a shared file.
// Staged names include the content hash and survive JSON path escaping.
func (d *DB) HasAssetFileReference(name string) bool {
	var found bool
	err := d.sql.QueryRow("SELECT EXISTS(SELECT 1 FROM docs WHERE deleted=0 AND instr(data,?)) OR EXISTS(SELECT 1 FROM images WHERE instr(path,?) OR instr(thumb,?)) OR EXISTS(SELECT 1 FROM runs WHERE instr(recipe,?))", name, name, name, name).Scan(&found)
	return err != nil || found
}
