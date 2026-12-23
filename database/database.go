package database

import (
	"DomainManager/config"
	"DomainManager/models"
	"log"
	"os"

	"github.com/glebarez/sqlite"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

var DB *gorm.DB

func Init() {
	var err error
	DB, err = gorm.Open(sqlite.Open(config.AppConfig.DBPath), &gorm.Config{})
	if err != nil {
		log.Fatalf("failed to connect database: %v", err)
	}

	if sqlDB, err := DB.DB(); err == nil {
		// SQLite only supports one writer at a time; bounding open connections
		// and configuring busy_timeout + WAL prevents transient SQLITE_BUSY errors.
		sqlDB.SetMaxOpenConns(1)
	}
	DB.Exec("PRAGMA journal_mode=WAL")
	DB.Exec("PRAGMA busy_timeout=5000")

	err = DB.AutoMigrate(
		&models.User{},
		&models.Domain{},
		&models.DomainPrice{},
		&models.Registrar{},
		&models.Certificate{},
		&models.NotificationChannel{},
		&models.NotificationLog{},
		&models.SystemSetting{},
		&models.UserOAuthBinding{},
		&models.ScheduledTask{},
	)
	if err != nil {
		log.Fatalf("failed to migrate database: %v", err)
	}

	seedAdmin()
	migrateUserRoleGroups()
	assignLegacyRegistrarOwners()
	migrateOauthBindings()
	log.Println("database initialized successfully")
}

// LoadSettingsIntoConfig loads runtime settings from the system_settings table
// into config.AppConfig. Missing settings are seeded with the current
// environment-derived defaults so the admin UI always shows a value.
func LoadSettingsIntoConfig() {
	if DB == nil {
		return
	}

	var rows []models.SystemSetting
	if err := DB.Find(&rows).Error; err != nil {
		log.Printf("failed to load settings from database: %v", err)
		return
	}

	values := map[string]string{}
	for _, r := range rows {
		values[r.Key] = r.Value
	}

	// Seed defaults for settings that do not exist yet (first startup).
	for _, key := range config.DBSettingKeys {
		if _, ok := values[key]; ok {
			continue
		}
		def := config.DefaultDBSettingValue(key)
		if def == "" {
			continue
		}
		if err := DB.Create(&models.SystemSetting{Key: key, Value: def}).Error; err != nil {
			log.Printf("failed to seed setting %s: %v", key, err)
		} else {
			values[key] = def
		}
	}

	config.ApplyDBSettings(values)
}

// migrateUserRoleGroups backfills the new role_group column from the legacy
// role column (removed from the model). It copies role -> role_group once and
// then clears the legacy role column so old values can never resurrect
// privileges (e.g. re-promoting a demoted admin on the next startup).
// Fresh databases do not have the legacy role column and skip this step.
func migrateUserRoleGroups() {
	var cols []struct {
		Name string
	}
	if err := DB.Raw("PRAGMA table_info(users)").Scan(&cols).Error; err != nil {
		log.Printf("failed to inspect users table: %v", err)
		return
	}
	hasRoleColumn := false
	for _, c := range cols {
		if c.Name == "role" {
			hasRoleColumn = true
			break
		}
	}
	if !hasRoleColumn {
		return
	}

	if err := DB.Exec("UPDATE users SET role_group = role WHERE role != '' AND role_group != role").Error; err != nil {
		log.Printf("failed to migrate user role groups: %v", err)
		return
	}
	if err := DB.Exec("UPDATE users SET role = '' WHERE role != ''").Error; err != nil {
		log.Printf("failed to clear legacy user roles: %v", err)
	}
}

func seedAdmin() {
	var count int64
	// Only bootstrap an admin on a completely empty user table. Recreating
	// admin/123456 whenever that username is missing would resurrect a public
	// password after the account was deleted.
	if err := DB.Model(&models.User{}).Count(&count).Error; err != nil {
		log.Printf("failed to count users: %v", err)
		return
	}
	if count > 0 {
		return
	}

	password := os.Getenv("ADMIN_PASSWORD")
	usingDefault := password == ""
	if usingDefault {
		password = "123456"
	}

	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		log.Printf("failed to hash admin password: %v", err)
		return
	}

	admin := models.User{
		Username:  "admin",
		Password:  string(hashedPassword),
		Nickname:  "管理员",
		Email:     "admin@domain-manager.local",
		RoleGroup: "admin",
	}

	if err := DB.Create(&admin).Error; err != nil {
		log.Printf("failed to create admin user: %v", err)
		return
	}

	if usingDefault {
		log.Println("WARNING: default admin account created with fallback password (username: admin, password: 123456). Change it immediately or set ADMIN_PASSWORD before first boot.")
	} else {
		log.Println("default admin account created (username: admin, password from ADMIN_PASSWORD)")
	}
}

// assignLegacyRegistrarOwners migrates registrar rows created before the
// per-user scoping was introduced (UserID == 0) to the first admin user.
func assignLegacyRegistrarOwners() {
	var adminUser models.User
	if err := DB.Where("role_group = ?", "admin").Order("id ASC").First(&adminUser).Error; err != nil {
		return
	}
	if err := DB.Model(&models.Registrar{}).Where("user_id = ?", 0).Update("user_id", adminUser.ID).Error; err != nil {
		log.Printf("failed to assign legacy registrars: %v", err)
	}
}

// migrateOauthBindings backfills user_oauth_bindings rows from the legacy
// oauth_provider / oauth_openid columns on users so third-party logins keep
// resolving to the same account after the binding table was introduced.
func migrateOauthBindings() {
	var users []models.User
	if err := DB.Where("oauth_provider != '' AND oauth_openid != ''").Find(&users).Error; err != nil {
		log.Printf("failed to load users for oauth binding migration: %v", err)
		return
	}
	for _, u := range users {
		var count int64
		DB.Model(&models.UserOAuthBinding{}).Where("user_id = ? AND provider = ? AND openid = ?", u.ID, u.OauthProvider, u.OauthOpenID).Count(&count)
		if count > 0 {
			continue
		}
		binding := models.UserOAuthBinding{
			UserID:   u.ID,
			Provider: u.OauthProvider,
			OpenID:   u.OauthOpenID,
			Nickname: u.Nickname,
			Avatar:   u.OauthAvatar,
		}
		if err := DB.Create(&binding).Error; err != nil {
			log.Printf("failed to migrate oauth binding for user %d: %v", u.ID, err)
		}
	}
}
