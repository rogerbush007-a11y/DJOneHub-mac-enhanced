package main

import (
	"crypto/md5"
	"errors"
	"fmt"
	"log"
	"regexp"
	"strings"
	"time"
)

const (
	qadbKeyPassword  = "SH_adb_quectel"
	md5CryptAlphabet = "./0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
)

// parseQADBKeyChallenge extracts the challenge returned by AT+QADBKEY?.
func parseQADBKeyChallenge(response string) string {
	re := regexp.MustCompile(`(?i)\+QADBKEY:\s*([0-9A-Za-z]+)`)
	match := re.FindStringSubmatch(response)
	if len(match) != 2 {
		return ""
	}
	return match[1]
}

// generateQADBKey derives the Quectel unlock key from the AT+QADBKEY?
// challenge. The module expects the first 16 characters of the MD5-crypt
// hash of "SH_adb_quectel" using the challenge as the salt.
func generateQADBKey(challenge string) string {
	challenge = strings.TrimSpace(challenge)
	if challenge == "" {
		return ""
	}
	hash := md5Crypt(qadbKeyPassword, challenge)
	if len(hash) < 28 {
		return ""
	}
	return hash[12:28]
}

// md5Crypt implements the FreeBSD MD5-crypt ("$1$") password hash.
func md5Crypt(password, salt string) string {
	if len(salt) > 8 {
		salt = salt[:8]
	}
	passwordBytes := []byte(password)
	saltBytes := []byte(salt)

	h := md5.New()
	h.Write(passwordBytes)
	h.Write([]byte("$1$"))
	h.Write(saltBytes)

	altInput := make([]byte, 0, len(passwordBytes)+len(saltBytes)+len(passwordBytes))
	altInput = append(altInput, passwordBytes...)
	altInput = append(altInput, saltBytes...)
	altInput = append(altInput, passwordBytes...)
	alt := md5.Sum(altInput)
	for remaining := len(passwordBytes); remaining > 0; remaining -= 16 {
		n := remaining
		if n > 16 {
			n = 16
		}
		h.Write(alt[:n])
	}
	for length := len(passwordBytes); length > 0; length >>= 1 {
		if length&1 != 0 {
			h.Write([]byte{0})
		} else {
			h.Write(passwordBytes[:1])
		}
	}
	digest := h.Sum(nil)

	for i := 0; i < 1000; i++ {
		round := md5.New()
		if i&1 != 0 {
			round.Write(passwordBytes)
		} else {
			round.Write(digest)
		}
		if i%3 != 0 {
			round.Write(saltBytes)
		}
		if i%7 != 0 {
			round.Write(passwordBytes)
		}
		if i&1 != 0 {
			round.Write(digest)
		} else {
			round.Write(passwordBytes)
		}
		digest = round.Sum(nil)
	}

	var builder strings.Builder
	builder.WriteString("$1$")
	builder.WriteString(salt)
	builder.WriteByte('$')
	encode := func(value uint32, count int) {
		for i := 0; i < count; i++ {
			builder.WriteByte(md5CryptAlphabet[value&0x3f])
			value >>= 6
		}
	}
	encode(uint32(digest[0])<<16|uint32(digest[6])<<8|uint32(digest[12]), 4)
	encode(uint32(digest[1])<<16|uint32(digest[7])<<8|uint32(digest[13]), 4)
	encode(uint32(digest[2])<<16|uint32(digest[8])<<8|uint32(digest[14]), 4)
	encode(uint32(digest[3])<<16|uint32(digest[9])<<8|uint32(digest[15]), 4)
	encode(uint32(digest[4])<<16|uint32(digest[10])<<8|uint32(digest[5]), 4)
	encode(uint32(digest[11]), 2)
	return builder.String()
}

// unlockModuleADB sends the derived QADBKEY so firmware stops masking the
// USBCFG ADB bit. Several QDC507 firmware builds return OK for an ADB-enabled
// USBCFG write but keep the ADB flag at 0 until this unlock is accepted.
func (a *app) unlockModuleADB() error {
	response, err := a.runATCommand(`AT+QADBKEY?`, 4*time.Second)
	if err != nil {
		return fmt.Errorf("读取 ADB 解锁挑战失败: %w", err)
	}
	challenge := parseQADBKeyChallenge(response)
	if challenge == "" {
		return fmt.Errorf("模块未返回 QADBKEY 挑战码: %s", strings.TrimSpace(response))
	}
	key := generateQADBKey(challenge)
	if key == "" {
		return errors.New("无法生成 ADB 解锁密钥")
	}
	unlock, err := a.runATCommand(`AT+QADBKEY="`+key+`"`, 5*time.Second)
	if err != nil {
		return fmt.Errorf("ADB 解锁命令失败: %w", err)
	}
	if atResponseIsError(unlock) {
		return fmt.Errorf("模块拒绝 ADB 解锁密钥: %s", strings.TrimSpace(unlock))
	}
	log.Printf("module setup: ADB unlock key accepted (challenge %s)", challenge)
	return nil
}

// runModuleSetupAT runs a setup-time AT command and, if the module detached
// because its USB composition changed, waits for re-enumeration and retries.
func (a *app) runModuleSetupAT(command string, timeout time.Duration) (string, error) {
	response, err := a.runATCommand(command, timeout)
	if err == nil {
		return response, nil
	}
	if !usbATErrorIndicatesReconnect(err) {
		return response, err
	}
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(time.Second)
		if openErr := a.ensureUSBAT(); openErr == nil && a.usbAT != nil {
			response, err = a.runATCommand(command, timeout)
			if err == nil {
				return response, nil
			}
			if !usbATErrorIndicatesReconnect(err) {
				return response, err
			}
		}
	}
	return response, err
}

func usbATErrorIndicatesReconnect(err error) bool {
	if err == nil {
		return false
	}
	text := strings.ToUpper(err.Error())
	return strings.Contains(text, "NO_DEVICE") ||
		strings.Contains(text, "NOT_FOUND") ||
		strings.Contains(text, "NOT CONNECTED") ||
		strings.Contains(text, "TIMED OUT") ||
		strings.Contains(text, "NOT OPEN") ||
		strings.Contains(text, "COOLING DOWN")
}
