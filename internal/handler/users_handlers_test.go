package handler

import (
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/myrteametrics/myrtea-engine-api/v5/internal/tests"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/security/permissions"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/security/users"
)

func TestDeleteUserSelf(t *testing.T) {
	userID := uuid.New()
	user := users.UserWithPermissions{
		User:        users.User{ID: userID},
		Permissions: []permissions.Permission{permissions.New(permissions.TypeUser, permissions.All, permissions.ActionDelete)},
	}
	rr := tests.BuildTestHandler(t, "DELETE", "/users/"+userID.String(), ``, "/users/{id}", DeleteUser, user)

	expected := `{"requestID":"","status":400,"type":"ResourceError","code":2001,"message":"Provided resource definition can be parsed, but is invalid","details":"you cannot delete your own user","key":"user.cannot_delete_self"}` + "\n"
	tests.CheckTestHandler(t, rr, http.StatusBadRequest, expected)
}
