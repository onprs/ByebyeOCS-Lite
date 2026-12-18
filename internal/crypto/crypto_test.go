package crypto

import (
	"bytes"
	"path/filepath"
	"testing"
)

func TestCipherEncryptDecryptAndAAD(t *testing.T) {
	keyPath := filepath.Join(t.TempDir(), "master.key")
	key, err := LoadOrCreateMasterKey(keyPath)
	if err != nil {
		t.Fatalf("生成主密钥失败: %v", err)
	}
	reloaded, err := LoadOrCreateMasterKey(keyPath)
	if err != nil {
		t.Fatalf("重复加载主密钥失败: %v", err)
	}
	if !bytes.Equal(key, reloaded) {
		t.Fatal("重复加载的主密钥不一致")
	}

	c, err := NewCipher(key)
	if err != nil {
		t.Fatalf("构造加密器失败: %v", err)
	}
	plain := []byte(`{"cookies":[{"name":"UID","value":"123"}]}`)
	ct, err := c.Encrypt(plain, "account-session:123")
	if err != nil {
		t.Fatalf("加密失败: %v", err)
	}
	got, err := c.Decrypt(ct, "account-session:123")
	if err != nil {
		t.Fatalf("解密失败: %v", err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatalf("解密结果不匹配: got=%q want=%q", got, plain)
	}
	if _, err := c.Decrypt(ct, "account-session:456"); err == nil {
		t.Fatal("错误 AAD 应当解密失败")
	}
}

func TestPasswordHashAndVerify(t *testing.T) {
	if _, err := HashPassword("short"); err == nil {
		t.Fatal("过短密码应当被拒绝")
	}
	hash, err := HashPassword("MyStrongPass#2026")
	if err != nil {
		t.Fatalf("计算密码哈希失败: %v", err)
	}
	if !VerifyPassword("MyStrongPass#2026", hash) {
		t.Fatal("正确密码校验失败")
	}
	if VerifyPassword("WrongPassword#2026", hash) {
		t.Fatal("错误密码不应通过校验")
	}
}

func TestMaskAccount(t *testing.T) {
	if got := MaskAccount("13812345678"); got != "138*****678" {
		t.Fatalf("手机号脱敏异常: %s", got)
	}
	if got := MaskAccount("abc"); got != "***" {
		t.Fatalf("短账号脱敏异常: %s", got)
	}
}
