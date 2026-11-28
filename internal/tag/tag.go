package tag

import (
	"time"

	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/utils/apierrors"
)

// Tag is a struct used to represent a tag (that either applies to a situation or a template instance)
type Tag struct {
	Id          int64     `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Color       string    `json:"color"`
	UpdatedAt   time.Time `json:"updatedAt"`
	CreatedAt   time.Time `json:"createdAt"`
}

// IsValid checks if a tag definition is valid and has no missing mandatory fields
func (t Tag) IsValid() (bool, error) {
	if t.Name == "" {
		return false, apierrors.Missing("name")
	}
	if len(t.Name) > 32 {
		return false, apierrors.TooLong("name", 32)
	}
	if t.Color == "" {
		return false, apierrors.Missing("color")
	}
	// color must be a hex color (#RRGGBB regex)
	if len(t.Color) != 7 || t.Color[0] != '#' {
		return false, apierrors.New(apierrors.KeyValidationInvalidColor, apierrors.Params{"field": "color"}, "invalid color")
	}

	return true, nil
}
