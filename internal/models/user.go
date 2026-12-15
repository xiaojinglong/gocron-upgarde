package models

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"strings"
	"time"

	"github.com/go-xorm/xorm"
	"github.com/ouqiang/gocron/internal/modules/utils"
	"golang.org/x/crypto/bcrypt"
)

const (
	legacyPasswordSaltLength = 6
	passwordHashPrefix       = "bcrypt-sha256:"
)

// 用户model
type User struct {
	Id          int       `json:"id" xorm:"pk autoincr notnull "`
	Name        string    `json:"name" xorm:"varchar(32) notnull unique"` // 用户名
	Password    string    `json:"-" xorm:"varchar(128) notnull"`          // 密码
	Salt        string    `json:"-" xorm:"char(6) notnull "`              // 密码盐值
	AuthVersion string    `json:"-" xorm:"'auth_version' varchar(32) notnull default ''"`
	Email       string    `json:"email" xorm:"varchar(50) notnull unique default '' "` // 邮箱
	Created     time.Time `json:"created" xorm:"datetime notnull created"`
	Updated     time.Time `json:"updated" xorm:"datetime updated"`
	IsAdmin     int8      `json:"is_admin" xorm:"tinyint notnull default 0"` // 是否是管理员 1:管理员 0:普通用户
	Status      Status    `json:"status" xorm:"tinyint notnull default 1"`   // 1: 正常 0:禁用
	BaseModel   `json:"-" xorm:"-"`
}

// 新增
func (user *User) Create() (int, error) {
	return user.CreateWithEngine(Db)
}

// CreateWithEngine inserts the account using the installation database engine.
func (user *User) CreateWithEngine(engine *xorm.Engine) (insertId int, err error) {
	hash, err := hashPassword(user.Password)
	if err != nil {
		return 0, err
	}
	version, err := newAuthVersion()
	if err != nil {
		return 0, err
	}
	user.Status = Enabled
	user.Salt = ""
	user.Password = hash
	user.AuthVersion = version

	_, err = engine.Insert(user)
	if err == nil {
		insertId = user.Id
	}

	return
}

// 更新
func (user *User) Update(id int, data CommonMap) (int64, error) {
	fields, err := versionedAccountFields(data)
	if err != nil {
		return 0, err
	}
	return Db.Table(user).ID(id).Update(fields)
}

func (user *User) UpdatePassword(id int, password string) (int64, error) {
	hash, err := hashPassword(password)
	if err != nil {
		return 0, err
	}
	return user.Update(id, CommonMap{"password": hash, "salt": ""})
}

// ChangePassword checks the exact account and rejects a concurrent credential or
// security-state change instead of overwriting it with a stale request.
func (user *User) ChangePassword(id int, oldPassword, newPassword string) (bool, error) {
	account := new(User)
	found, err := Db.ID(id).Where("status = ?", Enabled).Get(account)
	if err != nil || !found || !account.matchesPassword(oldPassword) {
		return false, err
	}
	hash, err := hashPassword(newPassword)
	if err != nil {
		return false, err
	}
	return account.replaceCredential(hash)
}

// 删除
func (user *User) Delete(id int) (int64, error) {
	// XORM uses nonzero bean fields as extra delete predicates. Use only the ID,
	// because the receiver may hold a previous password or account version.
	return Db.ID(id).Delete(new(User))
}

// 禁用
func (user *User) Disable(id int) (int64, error) {
	return user.Update(id, CommonMap{"status": Disabled})
}

// 激活
func (user *User) Enable(id int) (int64, error) {
	return user.Update(id, CommonMap{"status": Enabled})
}

// 验证用户名和密码
func (user *User) Match(username, password string) bool {
	where := "(name = ? OR email = ?) AND status =? "
	account := new(User)
	found, err := Db.Where(where, username, username, Enabled).Get(account)
	if err != nil || !found || !account.matchesPassword(password) {
		return false
	}
	if account.isLegacyPassword() || account.AuthVersion == "" {
		hash := account.Password
		if account.isLegacyPassword() {
			hash, err = hashPassword(password)
			if err != nil {
				return false
			}
		}
		updated, err := account.replaceCredential(hash)
		if err != nil || !updated {
			return false
		}
	}
	*user = *account
	return true
}

// 获取用户详情
func (user *User) Find(id int) error {
	_, err := Db.Id(id).Get(user)

	return err
}

// 用户名是否存在
func (user *User) UsernameExists(username string, uid int) (int64, error) {
	if uid > 0 {
		return Db.Where("name = ? AND id != ?", username, uid).Count(user)
	}

	return Db.Where("name = ?", username).Count(user)
}

// 邮箱地址是否存在
func (user *User) EmailExists(email string, uid int) (int64, error) {
	if uid > 0 {
		return Db.Where("email = ? AND id != ?", email, uid).Count(user)
	}

	return Db.Where("email = ?", email).Count(user)
}

func (user *User) List(params CommonMap) ([]User, error) {
	user.parsePageAndPageSize(params)
	list := make([]User, 0)
	err := Db.Desc("id").Limit(user.PageSize, user.pageLimitOffset()).Find(&list)

	return list, err
}

func (user *User) Total() (int64, error) {
	return Db.Count(user)
}

// Bcrypt only consumes up to 72 bytes. Domain-separated SHA-256 preserves
// verification of longer legacy passwords without silently ignoring a suffix.
func bcryptInput(password string) []byte {
	sum := sha256.Sum256([]byte("gocron/password/bcrypt-sha256/v1\x00" + password))
	return []byte(hex.EncodeToString(sum[:]))
}

func hashPassword(password string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword(bcryptInput(password), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	return passwordHashPrefix + string(hash), nil
}

func (user *User) isLegacyPassword() bool {
	return len(user.Password) == 32 && len(user.Salt) == legacyPasswordSaltLength
}

// MatchesBootstrapPassword verifies an existing setup account without modifying it.
func (user *User) MatchesBootstrapPassword(password string) bool {
	return user.Id > 0 && user.Status == Enabled && user.IsAdmin == 1 && user.matchesPassword(password)
}

func (user *User) matchesPassword(password string) bool {
	if user.isLegacyPassword() {
		return subtle.ConstantTimeCompare([]byte(user.Password), []byte(utils.Md5(password+user.Salt))) == 1
	}
	if hash, ok := strings.CutPrefix(user.Password, passwordHashPrefix); ok {
		return bcrypt.CompareHashAndPassword([]byte(hash), bcryptInput(password)) == nil
	}
	return false
}

func newAuthVersion() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(value[:]), nil
}

func versionedAccountFields(data CommonMap) (CommonMap, error) {
	version, err := newAuthVersion()
	if err != nil {
		return nil, err
	}
	fields := make(CommonMap, len(data)+1)
	for key, val := range data {
		fields[key] = val
	}
	fields["auth_version"] = version
	return fields, nil
}

func (user *User) replaceCredential(hash string) (bool, error) {
	fields, err := versionedAccountFields(CommonMap{"password": hash, "salt": ""})
	if err != nil {
		return false, err
	}
	changed, err := Db.Table(user).ID(user.Id).
		Where("password = ? AND salt = ? AND auth_version = ? AND status = ?", user.Password, user.Salt, user.AuthVersion, Enabled).
		Update(fields)
	if err != nil || changed != 1 {
		return false, err
	}
	user.Password = hash
	user.Salt = ""
	user.AuthVersion = fields["auth_version"].(string)
	return true, nil
}
