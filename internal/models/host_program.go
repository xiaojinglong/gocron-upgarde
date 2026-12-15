package models

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"strings"
	"time"

	"github.com/go-xorm/xorm"
)

const (
	// MaxHostProgramSize leaves room for ZIP metadata around the builder's
	// 32 MiB executable output limit.
	MaxHostProgramSize = 40 << 20
	nodeProgramDomain  = "gocron/node-program-at-rest/v1"
)

var (
	ErrHostProgramNotFound = errors.New("node program not found")
	errHostProgramInvalid  = errors.New("invalid node program record")
)

// HostProgram stores metadata for a previously generated node download. The
// encrypted attachment itself is kept beside the configuration so it survives
// restarts without placing tens of megabytes into a database row.
type HostProgram struct {
	ID          int64     `json:"id" xorm:"'id' bigint pk autoincr"`
	HostId      int16     `json:"host_id" xorm:"'host_id' smallint notnull index"`
	Generation  int64     `json:"generation" xorm:"bigint notnull default 0"`
	Format      string    `json:"format" xorm:"varchar(16) notnull"`
	Platform    string    `json:"platform" xorm:"varchar(16) notnull"`
	Filename    string    `json:"filename" xorm:"varchar(128) notnull"`
	Size        int64     `json:"size" xorm:"bigint notnull"`
	Sha256      string    `json:"sha256" xorm:"varchar(64) notnull"`
	StorageName string    `json:"-" xorm:"varchar(64) notnull"`
	Current     bool      `json:"current" xorm:"-"`
	Created     time.Time `json:"created" xorm:"datetime notnull created"`
}

func (*Migration) EnsureHostProgramSchema(engine *xorm.Engine) error {
	return engine.Sync2(&HostProgram{})
}

func ListHostPrograms(hostID int16) ([]HostProgram, error) {
	if hostID < 1 {
		return nil, errHostProgramInvalid
	}
	list := make([]HostProgram, 0)
	err := Db.Where("host_id = ?", hostID).Desc("id").Find(&list)
	return list, err
}

func FindHostProgram(id int64) (*HostProgram, error) {
	if id <= 0 {
		return nil, ErrHostProgramNotFound
	}
	program := new(HostProgram)
	found, err := Db.ID(id).Get(program)
	if err != nil || !found {
		return nil, ErrHostProgramNotFound
	}
	return program, nil
}

func nodeProgramAEAD(appSecret string) (cipher.AEAD, error) {
	if strings.TrimSpace(appSecret) == "" {
		return nil, ErrNodeKeyStorageUnavailable
	}
	mac := hmac.New(sha256.New, []byte(appSecret))
	mac.Write([]byte(nodeProgramDomain))
	derived := mac.Sum(nil)
	defer clear(derived)
	block, err := aes.NewCipher(derived)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func hostProgramAAD(program *HostProgram) []byte {
	aad := []byte(nodeProgramDomain)
	for _, value := range []string{
		program.Format, program.Platform, program.Filename, program.Sha256,
	} {
		aad = binary.BigEndian.AppendUint32(aad, uint32(len(value)))
		aad = append(aad, value...)
	}
	aad = binary.BigEndian.AppendUint16(aad, uint16(program.HostId))
	aad = binary.BigEndian.AppendUint64(aad, uint64(program.Generation))
	aad = binary.BigEndian.AppendUint64(aad, uint64(program.Size))
	return aad
}

func validHostProgramMetadata(program *HostProgram) bool {
	if program == nil || program.HostId < 1 || program.Generation < 0 || program.Size < 1 ||
		program.Size > MaxHostProgramSize || len(program.Format) == 0 || len(program.Format) > 16 ||
		len(program.Platform) == 0 || len(program.Platform) > 16 || len(program.Filename) == 0 ||
		len(program.Filename) > 128 || len(program.Sha256) != sha256.Size*2 {
		return false
	}
	for _, c := range program.Sha256 {
		if !(c >= '0' && c <= '9') && !(c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// SealHostProgram encrypts the generated attachment and authenticates its
// metadata as additional data. A row copied to another host, generation or
// filename must not decrypt.
func SealHostProgram(program *HostProgram, appSecret string, plain []byte) ([]byte, error) {
	if !validHostProgramMetadata(program) || len(plain) == 0 || int64(len(plain)) != program.Size {
		return nil, errHostProgramInvalid
	}
	aead, err := nodeProgramAEAD(appSecret)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	sealed := make([]byte, 0, len(nonce)+len(plain)+aead.Overhead())
	sealed = append(sealed, nonce...)
	sealed = aead.Seal(sealed, nonce, plain, hostProgramAAD(program))
	return sealed, nil
}

func OpenHostProgram(program *HostProgram, appSecret string, sealed []byte) ([]byte, error) {
	if !validHostProgramMetadata(program) {
		return nil, ErrHostProgramNotFound
	}
	aead, err := nodeProgramAEAD(appSecret)
	if err != nil {
		return nil, err
	}
	if len(sealed) < aead.NonceSize()+aead.Overhead()+1 {
		return nil, errHostProgramInvalid
	}
	nonce := sealed[:aead.NonceSize()]
	plain, err := aead.Open(nil, nonce, sealed[aead.NonceSize():], hostProgramAAD(program))
	if err != nil || int64(len(plain)) != program.Size {
		if plain != nil {
			clear(plain)
		}
		return nil, errHostProgramInvalid
	}
	digest := sha256.Sum256(plain)
	if program.Sha256 != hashHex(digest[:]) {
		clear(plain)
		return nil, errHostProgramInvalid
	}
	return plain, nil
}

func hashHex(data []byte) string {
	const digits = "0123456789abcdef"
	out := make([]byte, len(data)*2)
	for i, b := range data {
		out[i*2], out[i*2+1] = digits[b>>4], digits[b&15]
	}
	return string(out)
}
