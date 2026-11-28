package roles

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	uuid "github.com/google/uuid"
)

type Role struct {
	ID       uuid.UUID `json:"id"`
	Name     string    `json:"name"`
	HomePage *string   `json:"homePage,omitempty"`
}

const (
	// NameMaxLength is the maximum number of characters of a role name (varchar(100) in database)
	NameMaxLength = 100
	// HomePageMaxLength is the maximum number of characters of a role home page (varchar(255) in database)
	HomePageMaxLength = 255
)

// Normalize removes the spaces around the name, so that a name made only of spaces is seen as missing
// and a valid name is stored as it is displayed
func (role *Role) Normalize() {
	role.Name = strings.TrimSpace(role.Name)
}

// IsValid checks if a role is valid
// * Name must not be empty (nor made only of spaces)
// * Name must not exceed NameMaxLength characters
// * HomePage must not exceed HomePageMaxLength characters
func (role Role) IsValid() (bool, error) {
	if strings.TrimSpace(role.Name) == "" {
		return false, errors.New("missing Name")
	}
	if utf8.RuneCountInString(role.Name) > NameMaxLength {
		return false, fmt.Errorf("name must not exceed %d characters", NameMaxLength)
	}
	if role.HomePage != nil && utf8.RuneCountInString(*role.HomePage) > HomePageMaxLength {
		return false, fmt.Errorf("homePage must not exceed %d characters", HomePageMaxLength)
	}
	return true, nil
}
