package service

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/mediocregopher/radix/v4"
	log "github.com/sirupsen/logrus"

	"github.com/pilinux/gorest/config"
	"github.com/pilinux/gorest/database"
	"github.com/pilinux/gorest/database/model"
	"github.com/pilinux/gorest/lib"
	"github.com/pilinux/gorest/lib/middleware"
	"github.com/pilinux/libgo/timestring"
)

// passRecoverStoreScript stores the password-recovery secret as a Redis hash and
// sets its TTL in a single atomic step, so the code can never exist without an
// expiry. KEYS[1]=key, ARGV[1]=email field, ARGV[2]=value, ARGV[3]=ttl seconds.
// It returns the result of EXPIRE (1 on success).
var passRecoverStoreScript = radix.NewEvalScript(`
redis.call('HSET', KEYS[1], ARGV[1], ARGV[2])
return redis.call('EXPIRE', KEYS[1], ARGV[3])
`)

// GetClaims returns JWT custom claims.
func GetClaims(c *gin.Context) middleware.MyCustomClaims {
	// get claims
	claims := middleware.MyCustomClaims{
		AuthID:  c.GetUint64("authID"),
		Email:   c.GetString("email"),
		Role:    c.GetString("role"),
		Scope:   c.GetString("scope"),
		TwoFA:   c.GetString("tfa"),
		SiteLan: c.GetString("siteLan"),
		Custom1: c.GetString("custom1"),
		Custom2: c.GetString("custom2"),
	}

	return claims
}

// ValidateAuthID checks whether authID is missing.
func ValidateAuthID(authID uint64) bool {
	if authID == 0 {
		return false
	}

	// does it exist in the database
	return IsAuthIDValid(authID)
}

// ValidateUserID checks whether authID or email is missing.
func ValidateUserID(authID uint64, email string) bool {
	email = strings.TrimSpace(email)
	return authID != 0 && email != ""
}

// Validate2FA validates user-provided OTP.
func Validate2FA(encryptedMessage []byte, issuer string, userInput string) ([]byte, string, error) {
	configSecurity := config.GetConfig().Security
	otpByte, err := lib.ValidateTOTP(encryptedMessage, issuer, userInput)
	// client provided invalid OTP / internal error
	if err != nil {
		// client provided invalid OTP
		if len(otpByte) > 0 {
			return otpByte, configSecurity.TwoFA.Status.Invalid, err
		}

		// internal error
		return []byte{}, "", err
	}

	// validated
	return otpByte, configSecurity.TwoFA.Status.Verified, nil
}

// DelMem2FA deletes 2FA secrets from memory.
func DelMem2FA(authID uint64) {
	model.InMemorySecret2FA.Delete(authID)
}

// SendEmail sends a verification/password recovery email if
//
//   - required by the application
//   - an external email service is configured
//   - a redis database is configured
//
// and returns
//
//   - {true, nil} => email delivered successfully
//   - {false, nil} => email delivery not required/service not configured
//   - {false, error} => email delivery failed
func SendEmail(ctx context.Context, email string, emailType int, opts ...string) (bool, error) {
	// send email if required by the application
	appConfig := config.GetConfig()

	// is external email service activated
	if appConfig.EmailConf.Activate != config.Activated {
		return false, nil
	}

	// is verification/password recovery email required
	doSendEmail := (appConfig.Security.VerifyEmail &&
		(emailType == model.EmailTypeVerifyEmailNewAcc || emailType == model.EmailTypeVerifyUpdatedEmail)) ||

		(appConfig.Security.RecoverPass && emailType == model.EmailTypePassRecovery)
	if !doSendEmail {
		return false, nil
	}

	// is redis database activated
	if appConfig.Database.REDIS.Activate != config.Activated {
		return false, nil
	}

	data := struct {
		key   string
		value string
	}{}
	var keyTTL uint64
	var emailTag string
	var code uint64
	var codeUUIDv4 string

	// generate verification/password recovery code
	if emailType == model.EmailTypeVerifyEmailNewAcc || emailType == model.EmailTypeVerifyUpdatedEmail {
		if emailType == model.EmailTypeVerifyEmailNewAcc {
			data.key = model.EmailVerificationKeyPrefix
		}
		if emailType == model.EmailTypeVerifyUpdatedEmail {
			data.key = model.EmailUpdateKeyPrefix
		}

		if config.IsEmailVerificationCodeUUIDv4() {
			codeUUIDv4 = uuid.NewString()
			data.key += codeUUIDv4
		}
		if !config.IsEmailVerificationCodeUUIDv4() {
			code = lib.SecureRandomNumber(appConfig.EmailConf.EmailVerificationCodeLength)
			data.key += strconv.FormatUint(code, 10)
		}
		keyTTL = appConfig.EmailConf.EmailVerifyValidityPeriod
		emailTag = appConfig.EmailConf.EmailVerificationTag
	}
	if emailType == model.EmailTypePassRecovery {
		if config.IsPasswordRecoverCodeUUIDv4() {
			codeUUIDv4 = uuid.NewString()
			data.key = model.PasswordRecoveryKeyPrefix + codeUUIDv4
		}
		if !config.IsPasswordRecoverCodeUUIDv4() {
			code = lib.SecureRandomNumber(appConfig.EmailConf.PasswordRecoverCodeLength)
			data.key = model.PasswordRecoveryKeyPrefix + strconv.FormatUint(code, 10)
		}
		keyTTL = appConfig.EmailConf.PassRecoverValidityPeriod
		emailTag = appConfig.EmailConf.PasswordRecoverTag
	}
	data.value = email

	// when encryption at rest is used
	if config.IsCipher() {
		var err error

		// hash of the email in hexadecimal string format
		value, err := CalcHash(
			[]byte(email),
			config.GetConfig().Security.Blake2bSec,
		)
		if err != nil {
			log.WithContext(ctx).WithError(err).Error("error code: 406.1")
			return false, err
		}
		data.value = hex.EncodeToString(value)
	}

	// save in redis with expiry time
	client := database.GetRedis()
	if client == nil {
		log.WithContext(ctx).Error("error code: 400.0: redis client not initialized")
		return false, database.ErrRedisNotInitialized
	}
	redisConnTTL := appConfig.Database.REDIS.Conn.ConnTTL

	redisCtx, cancel := context.WithTimeout(context.Background(), time.Duration(redisConnTTL)*time.Second)
	defer cancel()

	// Set key and TTL atomically so a verification/recovery secret can never
	// exist in Redis without an expiry (a non-expiring code widens the window
	// for brute-force/replay).
	if emailType == model.EmailTypePassRecovery {
		// store password recovery as a hash (so the email value and the
		// failed-attempt counter share one key and one TTL) and set the TTL
		// atomically via a Lua script
		expireSet := 0
		if err := client.Do(redisCtx, passRecoverStoreScript.Cmd(&expireSet,
			[]string{data.key},
			model.PasswordRecoveryFieldEmail, data.value,
			strconv.FormatUint(keyTTL, 10))); err != nil {
			log.WithContext(ctx).WithError(err).Error("error code: 401.1")
			return false, err
		}
		if expireSet != 1 {
			log.WithContext(ctx).Error("error code: 401.2")
			return false, errors.New("failed to save in redis")
		}
	} else {
		r1 := ""
		if err := client.Do(redisCtx, radix.FlatCmd(&r1, "SET", data.key, data.value,
			"EX", strconv.FormatUint(keyTTL, 10))); err != nil {
			log.WithContext(ctx).WithError(err).Error("error code: 401.3")
			return false, err
		}
		if r1 != "OK" {
			log.WithContext(ctx).Error("error code: 401.4")
			return false, errors.New("failed to save in redis")
		}
	}

	// check which email service
	// for Postmark
	if appConfig.EmailConf.Provider == "postmark" {
		htmlModel := lib.HTMLModel(lib.StrArrHTMLModel(appConfig.EmailConf.HTMLModel))
		if code != 0 {
			htmlModel["secret_code"] = code
		}
		if code == 0 {
			htmlModel["secret_code"] = codeUUIDv4
		}
		htmlModel["email_validity_period"] = timestring.HourMinuteSecond(keyTTL)

		optsLen := len(opts)
		if optsLen > 0 {
			for i := range optsLen {
				key := fmt.Sprintf("additional_info_%d", i)
				htmlModel[key] = opts[i]
			}
		}

		params := PostmarkParams{}
		params.ServerToken = appConfig.EmailConf.APIToken

		if emailType == model.EmailTypeVerifyEmailNewAcc {
			params.TemplateID = appConfig.EmailConf.EmailVerificationTemplateID
		}

		if emailType == model.EmailTypePassRecovery {
			params.TemplateID = appConfig.EmailConf.PasswordRecoverTemplateID
		}

		if emailType == model.EmailTypeVerifyUpdatedEmail {
			params.TemplateID = appConfig.EmailConf.EmailUpdateVerifyTemplateID
		}

		params.From = appConfig.EmailConf.AddrFrom
		params.To = email
		params.Tag = emailTag
		params.TrackOpens = appConfig.EmailConf.TrackOpens
		params.TrackLinks = appConfig.EmailConf.TrackLinks
		params.MessageStream = appConfig.EmailConf.DeliveryType
		params.HTMLModel = htmlModel

		// send the email
		res, err := Postmark(params)
		if err != nil {
			log.WithContext(ctx).WithError(err).Error("error code: 405")
			return false, err
		}
		if res.Message != "OK" {
			return false, errors.New("email delivery failed")
		}

		return true, nil
	}

	// for Sequenzy
	if appConfig.EmailConf.Provider == "sequenzy" {
		htmlModel := lib.HTMLModel(lib.StrArrHTMLModel(appConfig.EmailConf.HTMLModel))
		var secretCode any = codeUUIDv4
		if code != 0 {
			secretCode = code
		}
		htmlModel["secret_code"] = secretCode
		validityPeriod := timestring.HourMinuteSecond(keyTTL)
		htmlModel["email_validity_period"] = validityPeriod

		for i := range len(opts) {
			key := fmt.Sprintf("additional_info_%d", i)
			htmlModel[key] = opts[i]
		}

		trackOpens := appConfig.EmailConf.TrackOpens
		params := SequenzyParams{
			APIToken:   appConfig.EmailConf.APIToken,
			From:       appConfig.EmailConf.AddrFrom,
			To:         email,
			Variables:  htmlModel,
			TrackOpens: &trackOpens,
			TrackLinks: appConfig.EmailConf.TrackLinks,
		}

		switch emailType {
		case model.EmailTypeVerifyEmailNewAcc:
			params.Slug = appConfig.EmailConf.EmailVerificationTemplateSlug
			if params.Slug == "" {
				params.Subject = "Verify your email address"
				params.Body = fmt.Sprintf(
					"<p>Your verification code is <strong>%v</strong>.</p><p>This code expires in %s.</p>",
					secretCode,
					validityPeriod,
				)
			}
		case model.EmailTypePassRecovery:
			params.Slug = appConfig.EmailConf.PasswordRecoverTemplateSlug
			if params.Slug == "" {
				params.Subject = "Password recovery code"
				params.Body = fmt.Sprintf(
					"<p>Your password recovery code is <strong>%v</strong>.</p><p>This code expires in %s.</p>",
					secretCode,
					validityPeriod,
				)
			}
		case model.EmailTypeVerifyUpdatedEmail:
			params.Slug = appConfig.EmailConf.EmailUpdateVerifyTemplateSlug
			if params.Slug == "" {
				params.Subject = "Verify your updated email address"
				params.Body = fmt.Sprintf(
					"<p>Your verification code is <strong>%v</strong>.</p><p>This code expires in %s.</p>",
					secretCode,
					validityPeriod,
				)
			}
		}

		res, err := Sequenzy(params)
		if err != nil {
			log.WithContext(ctx).WithError(err).Error("error code: 405")
			return false, err
		}
		if !res.Success {
			return false, errors.New("email delivery failed")
		}

		return true, nil
	}

	e := errors.New(
		"email delivery service provider: '" + appConfig.EmailConf.Provider + "' is unknown",
	)
	log.WithContext(ctx).WithError(e).Error("error code: 406")
	return false, e
}
