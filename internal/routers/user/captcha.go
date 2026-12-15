package user

import (
	"bytes"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"sync"
	"time"

	"github.com/ouqiang/gocron/internal/modules/utils"
	"gopkg.in/macaron.v1"
)

const (
	captchaTTL    = 2 * time.Minute
	captchaLimit  = 1024
	captchaDigits = 6
)

var loginCaptchas = newCaptchaStore(captchaTTL, captchaLimit)

type captchaChallenge struct {
	answer    string
	expiresAt time.Time
}

// The store is local to one GoCron process; restarting it invalidates outstanding challenges.
type captchaStore struct {
	mu      sync.Mutex
	entries map[string]captchaChallenge
	ttl     time.Duration
	limit   int
}

func newCaptchaStore(ttl time.Duration, limit int) *captchaStore {
	return &captchaStore{entries: make(map[string]captchaChallenge), ttl: ttl, limit: limit}
}

func (s *captchaStore) put(id, answer string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	var oldestID string
	var oldest time.Time
	for key, challenge := range s.entries {
		if !now.Before(challenge.expiresAt) {
			delete(s.entries, key)
		} else if oldest.IsZero() || challenge.expiresAt.Before(oldest) {
			oldestID, oldest = key, challenge.expiresAt
		}
	}
	if _, exists := s.entries[id]; exists {
		return false
	}
	if len(s.entries) >= s.limit {
		delete(s.entries, oldestID)
	}
	s.entries[id] = captchaChallenge{answer: answer, expiresAt: now.Add(s.ttl)}
	return true
}

func (s *captchaStore) consume(id, answer string, now time.Time) bool {
	s.mu.Lock()
	challenge, exists := s.entries[id]
	delete(s.entries, id)
	s.mu.Unlock()
	return exists && now.Before(challenge.expiresAt) && subtle.ConstantTimeCompare([]byte(challenge.answer), []byte(answer)) == 1
}

// LoginCaptcha issues a single-use numeric challenge; its answer is only shown in the PNG.
func LoginCaptcha(ctx *macaron.Context) string {
	ctx.Resp.Header().Set("Cache-Control", "no-store")
	ctx.Resp.Header().Set("Content-Type", "application/json; charset=utf-8")
	var json utils.JsonResponse

	var idBytes [16]byte
	rand.Read(idBytes[:])
	id := base64.RawURLEncoding.EncodeToString(idBytes[:])
	var answer [captchaDigits]byte
	for i := range answer {
		// Rejection sampling avoids bias and preserves leading zeros.
		var b [1]byte
		for {
			rand.Read(b[:])
			if b[0] < 250 {
				answer[i] = '0' + b[0]%10
				break
			}
		}
	}
	imageData, err := captchaPNG(answer)
	if err != nil || !loginCaptchas.put(id, string(answer[:]), time.Now()) {
		return json.Failure(utils.ServerError, "获取验证码失败，请重试")
	}
	return json.Success(utils.SuccessContent, struct {
		ID        string `json:"id"`
		Image     string `json:"image"`
		ExpiresIn int    `json:"expires_in"`
	}{id, "data:image/png;base64," + base64.StdEncoding.EncodeToString(imageData), int(captchaTTL / time.Second)})
}

// Five-column, seven-row glyphs keep the challenge independent of installed system fonts.
var captchaFont = [10][7]uint8{
	{14, 17, 19, 21, 25, 17, 14}, // 0
	{4, 12, 4, 4, 4, 4, 14},      // 1
	{14, 17, 1, 2, 4, 8, 31},     // 2
	{30, 1, 1, 14, 1, 1, 30},     // 3
	{2, 6, 10, 18, 31, 2, 2},     // 4
	{31, 16, 16, 30, 1, 1, 30},   // 5
	{6, 8, 16, 30, 17, 17, 14},   // 6
	{31, 1, 2, 4, 8, 8, 8},       // 7
	{14, 17, 17, 14, 17, 17, 14}, // 8
	{14, 17, 17, 15, 1, 2, 12},   // 9
}

func captchaPNG(answer [captchaDigits]byte) ([]byte, error) {
	const width, height = 160, 54
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{247, 249, 252, 255}), image.Point{}, draw.Src)
	var noise [540]byte
	rand.Read(noise[:])
	for i := 0; i < len(noise); i += 3 {
		x, y := int(noise[i])%width, int(noise[i+1])%height
		shade := 136 + noise[i+2]%96
		img.SetRGBA(x, y, color.RGBA{shade, shade, shade, 255})
	}
	for i, digit := range answer {
		x := 9 + i*24 + int(noise[i]%5)
		y := 7 + int(noise[i+6]%12)
		shear := int(noise[i+12]%3) - 1
		ink := image.NewUniform(color.RGBA{24 + noise[i+18]%35, 35 + noise[i+24]%35, 56 + noise[i+30]%35, 255})
		for row, bits := range captchaFont[digit-'0'] {
			for col := 0; col < 5; col++ {
				if bits&(16>>col) != 0 {
					left, top := x+3*col+shear*(row-3), y+4*row
					draw.Draw(img, image.Rect(left, top, left+3, top+4), ink, image.Point{}, draw.Src)
				}
			}
		}
	}
	var encoded bytes.Buffer
	err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&encoded, img)
	return encoded.Bytes(), err
}
