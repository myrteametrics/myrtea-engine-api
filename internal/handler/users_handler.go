package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"sort"

	"github.com/myrteametrics/myrtea-engine-api/v5/internal/utils/dbutils"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/security/permissions"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/security/roles"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/security/users"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/utils/apierrors"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/utils/httputil"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

// userCreationRequest is the body of a user creation: the user, its password, and optionally its roles
type userCreationRequest struct {
	users.UserWithPassword
	// Roles replaces the roles of the user when it is set (only the role ids are used), an empty list removes all its roles
	Roles *[]roles.Role `json:"roles"`
}

// userUpdateRequest is the body of a user update: the user, and optionally its roles
type userUpdateRequest struct {
	users.User
	// Roles replaces the roles of the user when it is set (only the role ids are used), an empty list removes all its roles
	Roles *[]roles.Role `json:"roles"`
}

// GetUserSelf godoc
//
//	@Id				GetUserSelf
//
//	@Summary		Get an user
//	@Description	Gets un user with the specified id.
//	@Tags			Users
//	@Produce		json
//	@Security		Bearer
//	@Security		ApiKeyAuth
//	@Success		200	{object}	users.UserWithPermissions	"status OK"
//	@Failure		400	{object}	httputil.APIError			"Bad Request"
//	@Failure		500	{object}	httputil.APIError			"Internal Server Error"
//	@Router			/engine/security/myself [get]
func GetUserSelf(w http.ResponseWriter, r *http.Request) {
	userCtx, found := GetUserFromContext(r)
	if !found {
		zap.L().Warn("No context user provided")
		httputil.Error(w, r, httputil.ErrAPIDBResourceNotFound, errors.New("no context user provided"))
		return
	}

	httputil.JSON(w, r, userCtx)
}

// GetUsers godoc
//
//	@Id				GetUsers
//
//	@Summary		Get all user users
//	@Description	Gets a list of all user users, with their roles.
//	@Tags			Users
//	@Produce		json
//	@Security		Bearer
//	@Security		ApiKeyAuth
//	@Success		200	{array}		users.UserWithRoles	"list of users"
//	@Failure		500	{object}	httputil.APIError	"Internal Server Error"
//	@Router			/admin/security/users [get]
func GetUsers(w http.ResponseWriter, r *http.Request) {
	userCtx, _ := GetUserFromContext(r)
	if !userCtx.HasPermission(permissions.New(permissions.TypeUser, permissions.All, permissions.ActionList)) {
		httputil.Error(w, r, httputil.ErrAPISecurityNoPermissions, errors.New("missing permission"))
		return
	}

	usersSlice, err := users.R().GetAll()
	if err != nil {
		zap.L().Error("GetUsers", zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIDBSelectFailed, err)
		return
	}

	rolesByUser, err := roles.R().GetAllByUser()
	if err != nil {
		zap.L().Error("GetUsers roles", zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIDBSelectFailed, err)
		return
	}

	sort.SliceStable(usersSlice, func(i, j int) bool {
		return usersSlice[i].LastName < usersSlice[j].LastName
	})

	usersWithRoles := make([]users.UserWithRoles, 0, len(usersSlice))
	for _, user := range usersSlice {
		userRoles := rolesByUser[user.ID]
		if userRoles == nil {
			userRoles = make([]roles.Role, 0)
		}
		usersWithRoles = append(usersWithRoles, users.UserWithRoles{User: user, Roles: userRoles})
	}

	httputil.JSON(w, r, usersWithRoles)
}

// GetUser godoc
//
//	@Id				GetUser
//
//	@Summary		Get an user user
//	@Description	Gets an user user with the specified id, with its roles
//	@Tags			Users
//	@Produce		json
//	@Param			id	path	string	true	"user ID"
//	@Security		Bearer
//	@Security		ApiKeyAuth
//	@Success		200	{object}	users.UserWithRoles	"user"
//	@Failure		400	{object}	httputil.APIError	"Bad Request"
//	@Failure		404	{object}	httputil.APIError	"Status Not Found"
//	@Failure		500	{object}	httputil.APIError	"Internal Server Error"
//	@Router			/admin/security/users/{id} [get]
func GetUser(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	userID, err := uuid.Parse(id)
	if err != nil {
		zap.L().Warn("Parse user id", zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIParsingUUID, err)
		return
	}

	userCtx, _ := GetUserFromContext(r)
	if !userCtx.HasPermission(permissions.New(permissions.TypeUser, userID.String(), permissions.ActionGet)) {
		httputil.Error(w, r, httputil.ErrAPISecurityNoPermissions, errors.New("missing permission"))
		return
	}

	user, found, err := getUserWithRoles(userID)
	if err != nil {
		zap.L().Error("Cannot get user", zap.String("uuid", userID.String()), zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIDBSelectFailed, err)
		return
	}
	if !found {
		zap.L().Warn("User not found", zap.String("uuid", userID.String()))
		httputil.Error(w, r, httputil.ErrAPIDBResourceNotFound, err)
		return
	}

	httputil.JSON(w, r, user)
}

// ValidateUser godoc
//
//	@Id				ValidateUser
//
//	@Summary		Validate a new user definition
//	@Description	Validate a new user definition
//	@Tags			Users
//	@Accept			json
//	@Produce		json
//	@Param			user	body	users.User	true	"user (json)"
//	@Security		Bearer
//	@Security		ApiKeyAuth
//	@Success		200	{object}	users.User			"user"
//	@Failure		400	{object}	httputil.APIError	"Bad Request"
//	@Failure		500	{object}	httputil.APIError	"Internal Server Error"
//	@Router			/admin/security/users/validate [post]
func ValidateUser(w http.ResponseWriter, r *http.Request) {
	var newUser users.UserWithPassword
	err := json.NewDecoder(r.Body).Decode(&newUser)
	if err != nil {
		zap.L().Warn("User json decode", zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIDecodeJSONBody, err)
		return
	}

	if ok, err := newUser.IsValid(); !ok {
		zap.L().Warn("User is not valid", zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIResourceInvalid, err)
		return
	}

	httputil.JSON(w, r, newUser)
}

// PostUser godoc
//
//	@Id				PostUser
//
//	@Summary		Create a new user
//	@Description	Add an user user to the user users. When "roles" is set, the user is created with these roles (only their ids are used).
//	@Tags			Users
//	@Accept			json
//	@Produce		json
//	@Param			user	body	users.UserWithRoles	true	"user (json)"
//	@Security		Bearer
//	@Security		ApiKeyAuth
//	@Success		200	{object}	users.UserWithRoles	"user"
//	@Failure		400	{object}	httputil.APIError	"Bad Request"
//	@Failure		500	{object}	httputil.APIError	"Internal Server Error"
//	@Router			/admin/security/users [post]
func PostUser(w http.ResponseWriter, r *http.Request) {
	userCtx, _ := GetUserFromContext(r)
	if !userCtx.HasPermission(permissions.New(permissions.TypeUser, permissions.All, permissions.ActionCreate)) {
		httputil.Error(w, r, httputil.ErrAPISecurityNoPermissions, errors.New("missing permission"))
		return
	}

	var request userCreationRequest
	err := json.NewDecoder(r.Body).Decode(&request)
	if err != nil {
		zap.L().Warn("User json decode", zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIDecodeJSONBody, err)
		return
	}

	if ok, err := request.UserWithPassword.IsValid(); !ok {
		zap.L().Warn("User is not valid", zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIResourceInvalid, err)
		return
	}

	var roleUUIDs []uuid.UUID
	if request.Roles != nil {
		roleUUIDs = rolesUUIDs(*request.Roles)
		if apiError, err := checkRolesExist(roleUUIDs); err != nil {
			httputil.Error(w, r, apiError, err)
			return
		}
	}

	userID, err := users.R().Create(request.UserWithPassword)
	if err != nil {
		zap.L().Error("PostUser.Create", zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIDBInsertFailed, err)
		return
	}

	if len(roleUUIDs) > 0 {
		err = users.R().SetUserRoles(userID, roleUUIDs)
		if err != nil {
			zap.L().Error("PostUser.SetUserRoles", zap.Error(err))
			// the user is removed, so that the creation can be retried with the same login
			if errDelete := users.R().Delete(userID); errDelete != nil {
				zap.L().Error("PostUser.Delete after SetUserRoles failure", zap.Error(errDelete))
			}
			httputil.Error(w, r, httputil.ErrAPIDBInsertFailed, err)
			return
		}
	}

	newUser, found, err := getUserWithRoles(userID)
	if err != nil {
		zap.L().Error("Cannot get user", zap.String("uuid", userID.String()), zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIDBSelectFailed, err)
		return
	}
	if !found {
		zap.L().Error("User not found after creation", zap.String("uuid", userID.String()))
		httputil.Error(w, r, httputil.ErrAPIDBResourceNotFoundAfterInsert, err)
		return
	}

	httputil.JSON(w, r, newUser)
}

// PutUser godoc
//
//	@Id				PutUser
//
//	@Summary		Update user
//	@Description	Updates the user user information concerning the user user with id. When "roles" is set, the roles of the user are replaced by these roles (only their ids are used, an empty list removes all its roles), otherwise they are left untouched.
//	@Tags			Users
//	@Accept			json
//	@Produce		json
//	@Param			id		path	string				true	"user ID"
//	@Param			user	body	users.UserWithRoles	true	"user (json)"
//	@Security		Bearer
//	@Security		ApiKeyAuth
//	@Success		200	{object}	users.UserWithRoles	"user"
//	@Failure		400	{object}	httputil.APIError	"Bad Request"
//	@Failure		404	{object}	httputil.APIError	"Status Not Found"
//	@Failure		500	{object}	httputil.APIError	"Internal Server Error"
//	@Router			/admin/security/users/{id} [put]
func PutUser(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	userID, err := uuid.Parse(id)
	if err != nil {
		zap.L().Warn("Parse user id", zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIParsingUUID, err)
		return
	}

	userCtx, _ := GetUserFromContext(r)
	if !userCtx.HasPermission(permissions.New(permissions.TypeUser, userID.String(), permissions.ActionUpdate)) {
		httputil.Error(w, r, httputil.ErrAPISecurityNoPermissions, errors.New("missing permission"))
		return
	}

	var request userUpdateRequest
	err = json.NewDecoder(r.Body).Decode(&request)
	if err != nil {
		zap.L().Warn("User json decode", zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIDecodeJSONBody, err)
		return
	}
	user := request.User
	user.ID = userID

	if ok, err := user.IsValid(); !ok {
		zap.L().Warn("User is not valid", zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIResourceInvalid, err)
		return
	}

	var roleUUIDs []uuid.UUID
	if request.Roles != nil {
		roleUUIDs = rolesUUIDs(*request.Roles)
		if apiError, err := checkRolesExist(roleUUIDs); err != nil {
			httputil.Error(w, r, apiError, err)
			return
		}
	}

	err = users.R().Update(user)
	if errors.Is(err, dbutils.ErrNoRowDeleted) {
		zap.L().Warn("User not found", zap.String("uuid", userID.String()))
		httputil.Error(w, r, httputil.ErrAPIDBResourceNotFound, err)
		return
	}
	if err != nil {
		zap.L().Error("PutUser.Update", zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIDBUpdateFailed, err)
		return
	}

	if request.Roles != nil {
		err = users.R().SetUserRoles(userID, roleUUIDs)
		if err != nil {
			zap.L().Error("PutUser.SetUserRoles", zap.Error(err))
			httputil.Error(w, r, httputil.ErrAPIDBUpdateFailed, err)
			return
		}
	}

	updatedUser, found, err := getUserWithRoles(userID)
	if err != nil {
		zap.L().Error("Cannot get user", zap.String("uuid", userID.String()), zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIDBSelectFailed, err)
		return
	}
	if !found {
		zap.L().Error("User not found after update", zap.String("uuid", userID.String()))
		httputil.Error(w, r, httputil.ErrAPIDBResourceNotFoundAfterInsert, err)
		return
	}

	httputil.JSON(w, r, updatedUser)
}

// DeleteUser godoc
//
//	@Id				DeleteUser
//
//	@Summary		Delete user
//	@Description	Deletes an user user, along with its links to its roles
//	@Tags			Users
//	@Produce		json
//	@Param			id	path	string	true	"user ID"
//	@Security		Bearer
//	@Security		ApiKeyAuth
//	@Success		200	{string}	string				"status OK"
//	@Failure		400	{object}	httputil.APIError	"Bad Request"
//	@Failure		404	{object}	httputil.APIError	"Status Not Found"
//	@Failure		500	{object}	httputil.APIError	"Internal Server Error"
//	@Router			/admin/security/users/{id} [delete]
func DeleteUser(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	userID, err := uuid.Parse(id)
	if err != nil {
		zap.L().Warn("Parse user id", zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIParsingUUID, err)
		return
	}

	userCtx, _ := GetUserFromContext(r)
	if !userCtx.HasPermission(permissions.New(permissions.TypeUser, userID.String(), permissions.ActionDelete)) {
		httputil.Error(w, r, httputil.ErrAPISecurityNoPermissions, errors.New("missing permission"))
		return
	}

	if userCtx.ID == userID {
		zap.L().Warn("A user cannot delete itself", zap.String("uuid", userID.String()))
		httputil.Error(w, r, httputil.ErrAPIResourceInvalid, apierrors.New(apierrors.KeyUserCannotDeleteSelf, nil, "you cannot delete your own user"))
		return
	}

	err = users.R().Delete(userID)
	if errors.Is(err, dbutils.ErrNoRowDeleted) {
		zap.L().Warn("User not found", zap.String("uuid", userID.String()))
		httputil.Error(w, r, httputil.ErrAPIDBResourceNotFound, err)
		return
	}
	if err != nil {
		zap.L().Error("Cannot delete user", zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIDBDeleteFailed, err)
		return
	}

	httputil.OK(w, r)
}

// SetUserRoles godoc
//
//	@Id				SetUserRoles
//
//	@Summary		Set roles on a user
//	@Description	Replaces the roles of a user (an empty list removes all its roles)
//	@Tags			Users
//	@Accept			json
//	@Produce		json
//	@Param			id		path	string		true	"user ID"
//	@Param			user	body	[]string	true	"List of roles UUIDs"
//	@Security		Bearer
//	@Security		ApiKeyAuth
//	@Success		200	{object}	users.UserWithRoles	"user"
//	@Failure		400	{object}	httputil.APIError	"Bad Request"
//	@Failure		404	{object}	httputil.APIError	"Status Not Found"
//	@Failure		500	{object}	httputil.APIError	"Internal Server Error"
//	@Router			/admin/security/users/{id}/roles [put]
func SetUserRoles(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	userID, err := uuid.Parse(id)
	if err != nil {
		zap.L().Warn("Parse user id", zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIParsingUUID, err)
		return
	}

	userCtx, _ := GetUserFromContext(r)
	if !userCtx.HasPermission(permissions.New(permissions.TypeUser, userID.String(), permissions.ActionUpdate)) {
		httputil.Error(w, r, httputil.ErrAPISecurityNoPermissions, errors.New("missing permission"))
		return
	}

	var rawRoleUUIDs []string
	err = json.NewDecoder(r.Body).Decode(&rawRoleUUIDs)
	if err != nil {
		zap.L().Warn("Invalid UUID", zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIDecodeJSONBody, err)
		return
	}

	roleUUIDs := make([]uuid.UUID, 0)

	for _, rawRoleUUID := range rawRoleUUIDs {
		roleUUID, err := uuid.Parse(rawRoleUUID)
		if err != nil {
			zap.L().Warn("Invalid UUID", zap.Error(err))
			httputil.Error(w, r, httputil.ErrAPIDecodeJSONBody, err)
			return
		}
		roleUUIDs = append(roleUUIDs, roleUUID)
	}

	_, found, err := users.R().Get(userID)
	if err != nil {
		zap.L().Error("Cannot get user", zap.String("uuid", userID.String()), zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIDBSelectFailed, err)
		return
	}
	if !found {
		zap.L().Warn("User not found", zap.String("uuid", userID.String()))
		httputil.Error(w, r, httputil.ErrAPIDBResourceNotFound, errors.New("user not found"))
		return
	}

	if apiError, err := checkRolesExist(roleUUIDs); err != nil {
		httputil.Error(w, r, apiError, err)
		return
	}

	err = users.R().SetUserRoles(userID, roleUUIDs)
	if err != nil {
		zap.L().Error("SetUserRoles", zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIDBUpdateFailed, err)
		return
	}

	user, found, err := getUserWithRoles(userID)
	if err != nil || !found {
		zap.L().Error("Cannot get user after setting its roles", zap.String("uuid", userID.String()), zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIDBSelectFailed, err)
		return
	}

	httputil.JSON(w, r, user)
}

// getUserWithRoles returns a user along with its roles
func getUserWithRoles(userID uuid.UUID) (users.UserWithRoles, bool, error) {
	user, found, err := users.R().Get(userID)
	if err != nil || !found {
		return users.UserWithRoles{}, found, err
	}
	userRoles, err := roles.R().GetAllForUser(userID)
	if err != nil {
		return users.UserWithRoles{}, false, err
	}
	return users.UserWithRoles{User: user, Roles: userRoles}, true, nil
}

// rolesUUIDs returns the ids of the given roles
func rolesUUIDs(userRoles []roles.Role) []uuid.UUID {
	roleUUIDs := make([]uuid.UUID, 0, len(userRoles))
	for _, role := range userRoles {
		roleUUIDs = append(roleUUIDs, role.ID)
	}
	return roleUUIDs
}

// checkRolesExist returns an invalid resource error naming the first role which does not exist
func checkRolesExist(roleUUIDs []uuid.UUID) (httputil.APIError, error) {
	for _, roleUUID := range roleUUIDs {
		_, found, err := roles.R().Get(roleUUID)
		if err != nil {
			zap.L().Error("Cannot get role", zap.String("uuid", roleUUID.String()), zap.Error(err))
			return httputil.ErrAPIDBSelectFailed, err
		}
		if !found {
			zap.L().Warn("Role not found", zap.String("uuid", roleUUID.String()))
			return httputil.ErrAPIResourceInvalid, apierrors.Errorf(apierrors.KeyRoleNotFound, apierrors.Params{"id": roleUUID.String()}, "role %s does not exist", roleUUID)
		}
	}
	return httputil.APIError{}, nil
}
