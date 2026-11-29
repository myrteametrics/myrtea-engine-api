package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/security/permissions"
)

// fakePermissionRepository keeps permissions in memory; the methods the tests do not use are not implemented
type fakePermissionRepository struct {
	permissions.Repository
	stored map[uuid.UUID]permissions.Permission
}

func (r fakePermissionRepository) Create(permission permissions.Permission) (uuid.UUID, error) {
	id := uuid.New()
	permission.ID = id
	r.stored[id] = permission
	return id, nil
}

func (r fakePermissionRepository) Update(permission permissions.Permission) error {
	r.stored[permission.ID] = permission
	return nil
}

func (r fakePermissionRepository) Get(id uuid.UUID) (permissions.Permission, bool, error) {
	permission, found := r.stored[id]
	return permission, found, nil
}

func TestPermissionWritesNeedTheMatchingAction(t *testing.T) {
	existing := uuid.New()
	repository := fakePermissionRepository{stored: map[uuid.UUID]permissions.Permission{existing: {ID: existing}}}
	defer permissions.ReplaceGlobals(repository)()

	router := chi.NewRouter()
	router.Post("/security/permissions", PostPermission)
	router.Put("/security/permissions/{id}", PutPermission)

	body := `{"resourceType": "situation", "resourceId": "*", "action": "get"}`
	action := func(a string) permissions.Permission {
		return permissions.New(permissions.TypePermission, permissions.All, a)
	}
	testCases := []struct {
		name   string
		method string
		target string
		perms  []permissions.Permission
		status int
	}{
		{"create with the list action only", "POST", "/security/permissions", []permissions.Permission{action(permissions.ActionList)}, http.StatusForbidden},
		{"create with the get action only", "POST", "/security/permissions", []permissions.Permission{action(permissions.ActionGet)}, http.StatusForbidden},
		{"create with the create action", "POST", "/security/permissions", []permissions.Permission{action(permissions.ActionCreate)}, http.StatusOK},
		{"update with the list action only", "PUT", "/security/permissions/" + existing.String(), []permissions.Permission{action(permissions.ActionList)}, http.StatusForbidden},
		{"update with the update action", "PUT", "/security/permissions/" + existing.String(), []permissions.Permission{action(permissions.ActionUpdate)}, http.StatusOK},
		{"update with the update action on this permission", "PUT", "/security/permissions/" + existing.String(),
			[]permissions.Permission{permissions.New(permissions.TypePermission, existing.String(), permissions.ActionUpdate)}, http.StatusOK},
		// Kept for the roles that were granted only the create action to edit permissions
		{"update with the create action", "PUT", "/security/permissions/" + existing.String(), []permissions.Permission{action(permissions.ActionCreate)}, http.StatusOK},
		{"update with the update action on another permission", "PUT", "/security/permissions/" + existing.String(),
			[]permissions.Permission{permissions.New(permissions.TypePermission, uuid.NewString(), permissions.ActionUpdate)}, http.StatusForbidden},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			before := len(repository.stored)
			req := newRequestWithUser(t, tc.method, tc.target, body, tc.perms...)
			rr := httptest.NewRecorder()
			router.ServeHTTP(rr, req)

			if rr.Code != tc.status {
				t.Errorf("wrong status code: got %v want %v (%s)", rr.Code, tc.status, rr.Body.String())
			}
			if tc.status == http.StatusForbidden && (len(repository.stored) != before || repository.stored[existing].ResourceType != "") {
				t.Errorf("a refused request must not write: %v", repository.stored)
			}
			if tc.status == http.StatusOK && tc.method == "PUT" {
				repository.stored[existing] = permissions.Permission{ID: existing}
			}
		})
	}
}
