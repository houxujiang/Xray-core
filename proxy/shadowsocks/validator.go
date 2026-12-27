package shadowsocks

import (
	"context"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"hash/crc64"
	"strings"
	"sync"

	"github.com/xtls/xray-core/common/dice"
	"github.com/xtls/xray-core/common/errors"
	"github.com/xtls/xray-core/common/protocol"
	"github.com/xtls/xray-core/transport/internet/stat"
)

// Validator stores valid Shadowsocks users.
type Validator struct {
	sync.RWMutex
	ctx   context.Context
	users []*protocol.MemoryUser
	udp   map[*protocol.MemoryUser]map[stat.Connection]struct{}

	behaviorSeed  uint64
	behaviorFused bool
}

func NewValidator(ctx context.Context) *Validator {
	return &Validator{ctx: ctx}
}

var ErrNotFound = errors.New("Not Found")

// Add a Shadowsocks user.
func (v *Validator) Add(u *protocol.MemoryUser) error {
	v.Lock()
	defer v.Unlock()

	account := u.Account.(*MemoryAccount)
	if !account.Cipher.IsAEAD() && len(v.users) > 0 {
		return errors.New("The cipher is not support Single-port Multi-user")
	}
	if account.Ctx == nil && v.ctx != nil {
		account.Ctx, account.Cancel = context.WithCancel(v.ctx)
	}
	v.users = append(v.users, u)

	if !v.behaviorFused {
		hashkdf := hmac.New(sha256.New, []byte("SSBSKDF"))
		hashkdf.Write(account.Key)
		v.behaviorSeed = crc64.Update(v.behaviorSeed, crc64.MakeTable(crc64.ECMA), hashkdf.Sum(nil))
	}

	return nil
}

// Register under the same lock as Del so revocation cannot miss a session
// that just authenticated.
func (v *Validator) bindUDP(user *protocol.MemoryUser, conn stat.Connection) bool {
	v.Lock()
	defer v.Unlock()
	if user.Account.(*MemoryAccount).Ctx.Err() != nil {
		return false
	}
	if v.udp == nil {
		v.udp = make(map[*protocol.MemoryUser]map[stat.Connection]struct{})
	}
	if v.udp[user] == nil {
		v.udp[user] = make(map[stat.Connection]struct{})
	}
	v.udp[user][conn] = struct{}{}
	return true
}

func (v *Validator) unbindUDP(user *protocol.MemoryUser, conn stat.Connection) {
	v.Lock()
	delete(v.udp[user], conn)
	if len(v.udp[user]) == 0 {
		delete(v.udp, user)
	}
	v.Unlock()
}

// Del a Shadowsocks user with a non-empty Email.
func (v *Validator) Del(email string) error {
	if email == "" {
		return errors.New("Email must not be empty.")
	}

	v.Lock()
	for i, user := range v.users {
		if !strings.EqualFold(user.Email, email) {
			continue
		}
		last := len(v.users) - 1
		v.users[i] = v.users[last]
		v.users[last] = nil
		v.users = v.users[:last]
		user.Account.(*MemoryAccount).Cancel()
		sessions := v.udp[user]
		delete(v.udp, user)
		v.Unlock()

		// Closing the source sessions wakes blocked reads outside the validator lock.
		for conn := range sessions {
			_ = conn.Close()
		}
		return nil
	}
	v.Unlock()
	return errors.New("User ", email, " not found.")
}

// GetByEmail Get a Shadowsocks user with a non-empty Email.
func (v *Validator) GetByEmail(email string) *protocol.MemoryUser {
	if email == "" {
		return nil
	}

	v.Lock()
	defer v.Unlock()

	email = strings.ToLower(email)
	for _, u := range v.users {
		if strings.EqualFold(u.Email, email) {
			return u
		}
	}
	return nil
}

// GetAll get all users
func (v *Validator) GetAll() []*protocol.MemoryUser {
	v.Lock()
	defer v.Unlock()
	dst := make([]*protocol.MemoryUser, len(v.users))
	copy(dst, v.users)
	return dst
}

// GetCount get users count
func (v *Validator) GetCount() int64 {
	v.Lock()
	defer v.Unlock()
	return int64(len(v.users))
}

// Get a Shadowsocks user.
func (v *Validator) Get(bs []byte, command protocol.RequestCommand) (u *protocol.MemoryUser, aead cipher.AEAD, ret []byte, ivLen int32, err error) {
	v.RLock()
	defer v.RUnlock()

	for _, user := range v.users {
		if account := user.Account.(*MemoryAccount); account.Cipher.IsAEAD() {
			// AEAD payload decoding requires the payload to be over 32 bytes
			if len(bs) < 32 {
				continue
			}

			aeadCipher := account.Cipher.(*AEADCipher)
			ivLen = aeadCipher.IVSize()
			iv := bs[:ivLen]
			subkey := make([]byte, 32)
			subkey = subkey[:aeadCipher.KeyBytes]
			hkdfSHA1(account.Key, iv, subkey)
			aead = aeadCipher.AEADAuthCreator(subkey)

			var matchErr error
			switch command {
			case protocol.RequestCommandTCP:
				data := make([]byte, 4+aead.NonceSize())
				ret, matchErr = aead.Open(data[:0], data[4:], bs[ivLen:ivLen+18], nil)
			case protocol.RequestCommandUDP:
				data := make([]byte, 8192)
				ret, matchErr = aead.Open(data[:0], data[8192-aead.NonceSize():8192], bs[ivLen:], nil)
			}

			if matchErr == nil {
				u = user
				return
			}
		} else {
			u = user
			ivLen = user.Account.(*MemoryAccount).Cipher.IVSize()
			return
		}
	}

	return nil, nil, nil, 0, ErrNotFound
}

func (v *Validator) GetBehaviorSeed() uint64 {
	v.Lock()
	defer v.Unlock()

	v.behaviorFused = true
	if v.behaviorSeed == 0 {
		v.behaviorSeed = dice.RollUint64()
	}
	return v.behaviorSeed
}
