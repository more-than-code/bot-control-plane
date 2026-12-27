package config

import "errors"

// minAccountSalt is the kit limiter's least salt, in bytes.
const minAccountSalt = 16

// LoadResendAPIKey is the Resend key from BOT_API_RESEND_API_KEY (value) or
// BOT_API_RESEND_API_KEY_FILE (path), with the rules of the other secrets.
func LoadResendAPIKey(value, path string) (string, error) {
	return loadSecretLine(value, path, "BOT_API_RESEND_API_KEY")
}

// LoadAccountSalt is the account limiter's salt from BOT_API_ACCOUNT_SALT
// (value) or BOT_API_ACCOUNT_SALT_FILE (path): one line of at least 16
// characters.
func LoadAccountSalt(value, path string) ([]byte, error) {
	const name = "BOT_API_ACCOUNT_SALT"
	line, err := loadSecretLine(value, path, name)
	if err != nil {
		return nil, err
	}
	if len(line) < minAccountSalt {
		return nil, errors.New(name + " is too short")
	}
	return []byte(line), nil
}

// LoadTurnstileSecretKey is the widget's secret key from
// BOT_API_TURNSTILE_SECRET_KEY (value) or BOT_API_TURNSTILE_SECRET_KEY_FILE
// (path), with the rules of the other secrets.
func LoadTurnstileSecretKey(value, path string) (string, error) {
	return loadSecretLine(value, path, "BOT_API_TURNSTILE_SECRET_KEY")
}

// LoadSealKey is the key that seals the connection to Defect Drainer, from
// BOT_SEAL_KEY (value) or BOT_SEAL_KEY_FILE (path): one line, "<id>:<32 random
// bytes in base64>". The kit's seal.Parse checks its form.
func LoadSealKey(value, path string) (string, error) {
	return loadSecretLine(value, path, "BOT_SEAL_KEY")
}

// LoadAssistantAPIKey is the support agent's model key, from
// BOT_ASSISTANT_API_KEY (value) or BOT_ASSISTANT_API_KEY_FILE (path).
func LoadAssistantAPIKey(value, path string) (string, error) {
	return loadSecretLine(value, path, "BOT_ASSISTANT_API_KEY")
}

func loadSecretLine(value, path, name string) (string, error) {
	line := value
	if value == "" {
		var err error
		if line, err = readSecretFile(path, name+"_FILE"); err != nil {
			return "", err
		}
	} else if err := envSecretLine(value, name); err != nil {
		return "", err
	}
	if line == "" {
		return "", errors.New(name + " is empty")
	}
	return line, nil
}
