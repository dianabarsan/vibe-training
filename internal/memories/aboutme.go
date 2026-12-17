package memories

import (
	"database/sql"
	"fmt"

	"github.com/dianabarsan/vibe-training/internal/db"
)

func scanAboutMe(rows *sql.Rows) (AboutMe, error) {
	var version AboutMe
	var created string
	err := rows.Scan(&version.ID, &version.Text, &created, &version.SplitStatus, &version.SplitError)
	if err != nil {
		return AboutMe{}, err
	}
	if version.CreatedAt, err = db.ParseTime(created); err != nil {
		return AboutMe{}, fmt.Errorf("about-me %d created_at: %w", version.ID, err)
	}
	return version, nil
}
