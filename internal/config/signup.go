package config

// SignupMode says how email signup behaves, based on which provider keys are set.
type SignupMode int

const (
	// SignupDirect creates accounts immediately: no email or bot-check keys are set.
	SignupDirect SignupMode = iota
	// SignupWithCode requires an emailed code, plus a bot check when Turnstile is configured.
	SignupWithCode
	// SignupUnavailable means the keys are only partly set. Signup is refused, because
	// falling back to an unchecked signup would silently drop the protection.
	SignupUnavailable
)

// SignupMode reports how email signup should behave.
func (c Config) SignupMode() SignupMode {
	switch {
	case c.ResendAPIKey == "" && c.EmailFrom == "" && c.TurnstileSiteKey == "" && c.TurnstileSecretKey == "":
		return SignupDirect
	case len(c.MissingSignupVars()) > 0:
		return SignupUnavailable
	default:
		return SignupWithCode
	}
}

// TurnstileEnabled reports whether both Turnstile keys are configured.
func (c Config) TurnstileEnabled() bool {
	return c.TurnstileSiteKey != "" && c.TurnstileSecretKey != ""
}

// MissingSignupVars names the variables that still have to be set for emailed codes to work.
func (c Config) MissingSignupVars() []string {
	var missing []string
	if c.ResendAPIKey == "" {
		missing = append(missing, "RESEND_API_KEY")
	}
	if c.EmailFrom == "" {
		missing = append(missing, "EMAIL_FROM")
	}
	if c.TurnstileSiteKey == "" && c.TurnstileSecretKey != "" {
		missing = append(missing, "TURNSTILE_SITE_KEY")
	}
	if c.TurnstileSecretKey == "" && c.TurnstileSiteKey != "" {
		missing = append(missing, "TURNSTILE_SECRET_KEY")
	}
	return missing
}
