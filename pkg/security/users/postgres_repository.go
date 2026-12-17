package users

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/myrteametrics/myrtea-engine-api/v5/internal/utils/dbutils"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/security/permissions"

	sq "github.com/Masterminds/squirrel"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"go.uber.org/zap"
)

const table = "users_v4"

var fields = []string{"id", "login", "created", "last_name", "first_name", "email", "phone"}

// PostgresRepository is a repository containing the user users data based on a PSQL database and
// implementing the repository interface
type PostgresRepository struct {
	conn *sqlx.DB
}

// NewPostgresRepository returns a new instance of PostgresRepository
func NewPostgresRepository(dbClient *sqlx.DB) Repository {
	r := PostgresRepository{
		conn: dbClient,
	}
	var ifm Repository = &r
	return ifm
}

// Get search and returns an User from the repository by its id
func (r *PostgresRepository) Get(userUUID uuid.UUID) (User, bool, error) {
	rows, err := r.newStatement().
		Select(fields...).
		From(table).
		Where("id = ?", userUUID).
		Query()
	if err != nil {
		return User{}, false, err
	}
	defer rows.Close()
	return dbutils.ScanFirstStruct[User](rows)
}

// Create creates a new User in the repository
func (r *PostgresRepository) Create(user UserWithPassword) (uuid.UUID, error) {
	newUUID := uuid.New()
	_, err := r.newStatement().
		Insert(table).
		Columns(append(fields, "password")...).
		Values(newUUID,
			user.Login,
			time.Now(),
			user.LastName,
			user.FirstName,
			user.Email,
			user.Phone,
			sq.Expr("crypt(? , gen_salt('bf'))", user.Password),
		).
		Exec()
	if err != nil {
		return uuid.UUID{}, err
	}
	return newUUID, nil
}

// Update updates an User in the repository
func (r *PostgresRepository) Update(user User) error {
	result, err := r.newStatement().
		Update(table).
		Set("login", user.Login).
		Set("last_name", user.LastName).
		Set("first_name", user.FirstName).
		Set("email", user.Email).
		Set("phone", user.Phone).
		Where("id = ?", user.ID).
		Exec()
	if err != nil {
		return err
	}
	return dbutils.CheckRowAffected(result, 1)
}

// UpdateWithPassword updates an User in the repository with a new password
func (r *PostgresRepository) UpdateWithPassword(user UserWithPassword) error {
	result, err := r.newStatement().
		Update(table).
		Set("login", user.Login).
		Set("last_name", user.LastName).
		Set("first_name", user.FirstName).
		Set("email", user.Email).
		Set("phone", user.Phone).
		Set("password", sq.Expr("crypt(? ,gen_salt('md5'))", user.Password)).
		Where("id = ?", user.ID).
		Exec()
	if err != nil {
		return err
	}
	return dbutils.CheckRowAffected(result, 1)
}

// Delete deletes an User in the repository, along with its links to its roles and its issue detection feedbacks
func (r *PostgresRepository) Delete(uuid uuid.UUID) error {
	tx, err := r.conn.Begin()
	if err != nil {
		return err
	}
	for _, linkTable := range []string{"users_roles_v4", "issue_detection_feedback_v3"} {
		_, err = r.newTransactionStatement(tx).Delete(linkTable).Where("user_id = ?", uuid).Exec()
		if err != nil {
			tx.Rollback()
			return err
		}
	}
	result, err := r.newTransactionStatement(tx).
		Delete(table).
		Where("id = ?", uuid).
		Exec()
	if err != nil {
		tx.Rollback()
		return err
	}
	if err := dbutils.CheckRowAffected(result, 1); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

// GetAll returns all Users in the repository
func (r *PostgresRepository) GetAll() ([]User, error) {
	rows, err := r.newStatement().
		Select(fields...).
		From(table).
		Query()
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return dbutils.ScanAllStruct[User](rows)
}

// GetAll returns all Users in the repository
func (r *PostgresRepository) GetAllForRole(roleUUID uuid.UUID) ([]User, error) {
	rows, err := r.newStatement().
		Select(fields...).
		From(table).
		InnerJoin("users_roles_v4 on users_v4.id = users_roles_v4.user_id").
		Where("users_roles_v4.role_id = ?", roleUUID).
		Query()
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return dbutils.ScanAllStruct[User](rows)
}

// SetUserRoles replaces the roles of a user (an empty list removes all its roles)
func (r *PostgresRepository) SetUserRoles(userUUID uuid.UUID, roleUUIDs []uuid.UUID) error {
	ctx := context.Background()
	tx, err := r.conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	_, err = r.newTransactionStatement(tx).Delete("users_roles_v4").Where("user_id = ?", userUUID).Exec()
	if err != nil {
		tx.Rollback()
		return err
	}

	// the link table has no primary key, so a role listed twice would be linked twice
	uniqueRoleUUIDs := make([]uuid.UUID, 0, len(roleUUIDs))
	seen := make(map[uuid.UUID]bool, len(roleUUIDs))
	for _, roleUUID := range roleUUIDs {
		if !seen[roleUUID] {
			seen[roleUUID] = true
			uniqueRoleUUIDs = append(uniqueRoleUUIDs, roleUUID)
		}
	}

	if len(uniqueRoleUUIDs) > 0 {
		stmt := r.newTransactionStatement(tx).Insert("users_roles_v4").Columns("user_id", "role_id")
		for _, roleUUID := range uniqueRoleUUIDs {
			stmt = stmt.Values(userUUID, roleUUID)
		}
		result, err := stmt.Exec()
		if err != nil {
			tx.Rollback()
			return err
		}
		if err := dbutils.CheckRowAffected(result, int64(len(uniqueRoleUUIDs))); err != nil {
			tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

const (
	superUserLogin    = "admin"
	superUserRoleName = "superuser"
)

// CreateSuperUserIfNotExists creates the superuser if it does not exist, and grants it a role holding the
// "*/*/*" permission if it has no permission at all (a superuser which already has rights is left untouched)
// Make sure to change the password in production
func (r *PostgresRepository) CreateSuperUserIfNotExists() error {
	var userID uuid.UUID
	err := r.conn.Get(&userID, `SELECT id FROM users_v4 WHERE login = $1`, superUserLogin)
	if errors.Is(err, sql.ErrNoRows) {
		userID, err = r.Create(UserWithPassword{
			User: User{
				ID:        uuid.New(),
				Login:     superUserLogin,
				Created:   time.Now(),
				LastName:  "admin",
				FirstName: "admin",
				Email:     "admin@myrtea.ai",
				Phone:     "",
			},
			Password: "myrtea",
		})
	}
	if err != nil {
		return err
	}

	return r.grantSuperUserRights(userID)
}

// grantSuperUserRights links the user to the superuser role (holding the "*/*/*" permission) if the user has no permission.
// Existing role, permission and links are reused, so it can safely be called on each startup.
func (r *PostgresRepository) grantSuperUserRights(userID uuid.UUID) error {
	tx, err := r.conn.Beginx()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var hasPermissions bool
	err = tx.Get(&hasPermissions, `SELECT EXISTS (
		SELECT 1 FROM users_roles_v4
		INNER JOIN roles_permissions_v4 ON roles_permissions_v4.role_id = users_roles_v4.role_id
		WHERE users_roles_v4.user_id = $1)`, userID)
	if err != nil {
		return err
	}
	if hasPermissions {
		return nil
	}

	var roleID uuid.UUID
	err = tx.Get(&roleID, `SELECT id FROM roles_v4 WHERE name = $1`, superUserRoleName)
	if errors.Is(err, sql.ErrNoRows) {
		roleID = uuid.New()
		_, err = tx.Exec(`INSERT INTO roles_v4 (id, name) VALUES ($1, $2)`, roleID, superUserRoleName)
	}
	if err != nil {
		return err
	}

	var permissionID uuid.UUID
	err = tx.Get(&permissionID, `SELECT id FROM permissions_v4
		WHERE resource_type = $1 AND resource_id = $1 AND action = $1 LIMIT 1`, permissions.All)
	if errors.Is(err, sql.ErrNoRows) {
		permissionID = uuid.New()
		_, err = tx.Exec(`INSERT INTO permissions_v4 (id, resource_type, resource_id, action) VALUES ($1, $2, $2, $2)`,
			permissionID, permissions.All)
	}
	if err != nil {
		return err
	}

	_, err = tx.Exec(`INSERT INTO roles_permissions_v4 (role_id, permission_id)
		SELECT $1::uuid, $2::uuid
		WHERE NOT EXISTS (SELECT 1 FROM roles_permissions_v4 WHERE role_id = $1::uuid AND permission_id = $2::uuid)`,
		roleID, permissionID)
	if err != nil {
		return err
	}

	_, err = tx.Exec(`INSERT INTO users_roles_v4 (user_id, role_id)
		SELECT $1::uuid, $2::uuid
		WHERE NOT EXISTS (SELECT 1 FROM users_roles_v4 WHERE user_id = $1::uuid AND role_id = $2::uuid)`,
		userID, roleID)
	if err != nil {
		return err
	}

	if err = tx.Commit(); err != nil {
		return err
	}
	zap.L().Info("Superuser granted the superuser role", zap.String("login", superUserLogin), zap.String("role", superUserRoleName))
	return nil
}

func (r *PostgresRepository) newTransactionStatement(tx *sql.Tx) sq.StatementBuilderType {
	return sq.StatementBuilder.PlaceholderFormat(sq.Dollar).RunWith(tx)
}

func (r *PostgresRepository) newStatement() sq.StatementBuilderType {
	return sq.StatementBuilder.PlaceholderFormat(sq.Dollar).RunWith(r.conn.DB)
}
