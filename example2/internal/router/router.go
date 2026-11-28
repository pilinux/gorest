// Package router contains all routes of the example2 application.
package router

import (
	"github.com/gin-gonic/gin"

	gconfig "github.com/pilinux/gorest/config"
	gcontroller "github.com/pilinux/gorest/controller"
	gdb "github.com/pilinux/gorest/database"
	glib "github.com/pilinux/gorest/lib"
	gmiddleware "github.com/pilinux/gorest/lib/middleware"
	gservice "github.com/pilinux/gorest/service"

	"github.com/pilinux/gorest/example2/internal/handler"
	"github.com/pilinux/gorest/example2/internal/repo"
	"github.com/pilinux/gorest/example2/internal/service"
)

// SetupRouter sets up all the routes.
func SetupRouter(configure *gconfig.Configuration) (*gin.Engine, error) {
	// Set Gin mode
	if gconfig.IsProd() {
		gin.SetMode(gin.ReleaseMode)
	}

	// gin.Default() = gin.New() + gin.Logger() + gin.Recovery()
	r := gin.Default()

	// Which proxy to trust:
	err := r.SetTrustedProxies(nil)
	if err != nil {
		return r, err
	}

	// when using Cloudflare's CDN:
	// router.TrustedPlatform = gin.PlatformCloudflare
	//
	// when running on Google App Engine:
	// router.TrustedPlatform = gin.PlatformGoogleAppEngine
	//
	/*
		when using apache or nginx reverse proxy
		without Cloudflare's CDN or Google App Engine

		config for nginx:
		=================
		proxy_set_header X-Real-IP       $remote_addr;
		proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
	*/
	// router.TrustedPlatform = "X-Real-Ip"
	//
	// set TrustedPlatform to get the real client IP
	trustedPlatform := configure.Security.TrustedPlatform
	if trustedPlatform == "cf" {
		trustedPlatform = gin.PlatformCloudflare
	}
	if trustedPlatform == "google" {
		trustedPlatform = gin.PlatformGoogleAppEngine
	}
	r.TrustedPlatform = trustedPlatform

	// CORS
	if gconfig.IsCORS() {
		r.Use(gmiddleware.CORS(configure.Security.CORS))
	}

	// Origin
	if gconfig.IsOriginCheck() {
		r.Use(gmiddleware.CheckOrigin(gmiddleware.GetCORS().AllowedOrigins))
	}

	// Sentry.io
	if gconfig.IsSentry() {
		_, err := gmiddleware.InitSentry(
			configure.Logger.SentryDsn,
			configure.Server.ServerEnv,
			configure.Version,
			configure.Logger.PerformanceTracing,
			configure.Logger.TracesSampleRate,
		)
		if err != nil {
			return r, err
		}
		r.Use(gmiddleware.SentryCapture())
	}

	// WAF
	if gconfig.IsWAF() {
		r.Use(gmiddleware.Firewall(
			configure.Security.Firewall.ListType,
			configure.Security.Firewall.IP,
		))
	}

	// Rate Limiter
	if gconfig.IsRateLimit() {
		// create a rate limiter instance
		limiterInstance, err := glib.InitRateLimiter(
			configure.Security.RateLimit,
			trustedPlatform,
		)
		if err != nil {
			return r, err
		}
		r.Use(gmiddleware.RateLimit(limiterInstance, configure.Security.RateLimitExclude...))
	}

	// Render HTML
	if gconfig.IsTemplatingEngine() {
		r.Use(gmiddleware.Pongo2(configure.ViewConfig.Directory))
	}

	// API Status
	r.GET("", handler.APIStatus)
	// Health check
	r.GET("health", handler.APIStatus)

	// API:v1.0
	v1 := r.Group("/api/v1/")
	{
		// RDBMS
		if gconfig.IsRDBMS() {
			// Register - no JWT required
			v1.POST("register", gcontroller.CreateUserAuth)

			// Verify email
			if gconfig.IsEmailVerificationService() {
				if gconfig.IsRedis() {
					v1.POST("verify", gcontroller.VerifyEmail)
					v1.POST("resend-verification-email", gcontroller.CreateVerificationEmail)
					v1.POST("verify-updated-email", gcontroller.VerifyUpdatedEmail)
				}
			}

			// Login - app issues JWT
			// - if cookie management is enabled, save tokens on client browser
			v1.POST("login", gcontroller.Login)

			// Logout
			// - if cookie management is enabled, delete tokens from cookies
			// - if Redis is enabled, save tokens in a blacklist until TTL
			rLogout := v1.Group("logout")
			rLogout.Use(gmiddleware.JWT()).Use(gmiddleware.RefreshJWT()).Use(gservice.JWTBlacklistChecker())
			rLogout.POST("", gcontroller.Logout)

			// Refresh - app issues new JWT
			// - if cookie management is enabled, save tokens on client browser
			rJWT := v1.Group("refresh")
			rJWT.Use(gmiddleware.RefreshJWT()).Use(gservice.JWTBlacklistChecker())
			rJWT.POST("", gcontroller.Refresh)

			// Double authentication
			if gconfig.Is2FA() {
				r2FA := v1.Group("2fa")
				r2FA.Use(gmiddleware.JWT()).Use(gservice.JWTBlacklistChecker())
				r2FA.POST("setup", gcontroller.Setup2FA)
				r2FA.POST("activate", gcontroller.Activate2FA)
				r2FA.POST("validate", gcontroller.Validate2FA)
				r2FA.POST("validate-backup-code", gcontroller.ValidateBackup2FA)

				r2FA.Use(gmiddleware.TwoFA(
					configure.Security.TwoFA.Status.On,
					configure.Security.TwoFA.Status.Off,
					configure.Security.TwoFA.Status.Verified,
				))
				// get 2FA backup codes
				r2FA.POST("create-backup-codes", gcontroller.CreateBackup2FA)
				// disable 2FA
				r2FA.POST("deactivate", gcontroller.Deactivate2FA)
			}

			// Update/reset password
			// Reset forgotten password - public routes
			if gconfig.IsEmailService() {
				rPassPublic := v1.Group("password")
				// send password recovery email
				rPassPublic.POST("forgot", gcontroller.PasswordForgot)
				// recover account and set new password
				rPassPublic.POST("reset", gcontroller.PasswordRecover)
			}
			// Change password while logged in - protected routes
			rPassAuth := v1.Group("password")
			rPassAuth.Use(gmiddleware.JWT()).Use(gservice.JWTBlacklistChecker())
			if gconfig.Is2FA() {
				rPassAuth.Use(gmiddleware.TwoFA(
					configure.Security.TwoFA.Status.On,
					configure.Security.TwoFA.Status.Off,
					configure.Security.TwoFA.Status.Verified,
				))
			}
			rPassAuth.POST("edit", gcontroller.PasswordUpdate)

			// Change existing email - protected routes
			rEmail := v1.Group("email")
			rEmail.Use(gmiddleware.JWT()).Use(gservice.JWTBlacklistChecker())
			if gconfig.Is2FA() {
				rEmail.Use(gmiddleware.TwoFA(
					configure.Security.TwoFA.Status.On,
					configure.Security.TwoFA.Status.Off,
					configure.Security.TwoFA.Status.Verified,
				))
			}
			// add new email to replace the existing one
			rEmail.POST("update", gcontroller.UpdateEmail)
			// retrieve the email which needs to be verified
			rEmail.GET("unverified", gcontroller.GetUnverifiedEmail)
			// resend verification code to verify the modified email address
			rEmail.POST("resend-verification-email", gcontroller.ResendVerificationCodeToModifyActiveEmail)

			// db client
			db := gdb.GetDB()
			if db == nil {
				return r, gdb.ErrDBNotInitialized
			}

			userRepo := repo.NewUserRepo(db)
			postRepo := repo.NewPostRepo(db)
			hobbyRepo := repo.NewHobbyRepo(db)

			// User
			userSrv := service.NewUserService(userRepo, postRepo, hobbyRepo)
			userAPI := handler.NewUserAPI(userSrv)

			rUsersPublic := v1.Group("users")
			rUsersPublic.GET("", userAPI.GetUsers)    // Not protected
			rUsersPublic.GET("/:id", userAPI.GetUser) // Not protected

			rUsersAuth := v1.Group("users")
			rUsersAuth.Use(gmiddleware.JWT())
			rUsersAuth.Use(gservice.JWTBlacklistChecker())
			if gconfig.Is2FA() {
				rUsersAuth.Use(gmiddleware.TwoFA(
					configure.Security.TwoFA.Status.On,
					configure.Security.TwoFA.Status.Off,
					configure.Security.TwoFA.Status.Verified,
				))
			}
			rUsersAuth.POST("", userAPI.CreateUser)   // Protected
			rUsersAuth.PUT("", userAPI.UpdateUser)    // Protected
			rUsersAuth.DELETE("", userAPI.DeleteUser) // Protected, irreversible

			// Post
			postSrv := service.NewPostService(postRepo, userRepo)
			postAPI := handler.NewPostAPI(postSrv)

			rPostsPublic := v1.Group("posts")
			rPostsPublic.GET("", postAPI.GetPosts)    // Not protected
			rPostsPublic.GET("/:id", postAPI.GetPost) // Not protected

			rPostsAuth := v1.Group("posts")
			rPostsAuth.Use(gmiddleware.JWT())
			rPostsAuth.Use(gservice.JWTBlacklistChecker())
			if gconfig.Is2FA() {
				rPostsAuth.Use(gmiddleware.TwoFA(
					configure.Security.TwoFA.Status.On,
					configure.Security.TwoFA.Status.Off,
					configure.Security.TwoFA.Status.Verified,
				))
			}
			rPostsAuth.POST("", postAPI.CreatePost)                // Protected
			rPostsAuth.PUT("/:id", postAPI.UpdatePost)             // Protected
			rPostsAuth.DELETE("/:id", postAPI.DeletePost)          // Protected
			rPostsAuth.DELETE("all", postAPI.DeleteAllPostsOfUser) // Protected

			// Hobby
			hobbySrv := service.NewHobbyService(hobbyRepo, userRepo)
			hobbyAPI := handler.NewHobbyAPI(hobbySrv)

			rHobbiesPublic := v1.Group("hobbies")
			rHobbiesPublic.GET("", hobbyAPI.GetHobbies)   // Not protected
			rHobbiesPublic.GET("/:id", hobbyAPI.GetHobby) // Not protected

			rHobbiesAuth := v1.Group("hobbies")
			rHobbiesAuth.Use(gmiddleware.JWT())
			rHobbiesAuth.Use(gservice.JWTBlacklistChecker())
			if gconfig.Is2FA() {
				rHobbiesAuth.Use(gmiddleware.TwoFA(
					configure.Security.TwoFA.Status.On,
					configure.Security.TwoFA.Status.Off,
					configure.Security.TwoFA.Status.Verified,
				))
			}
			rHobbiesAuth.GET("me", hobbyAPI.GetHobbiesMe)             // Protected
			rHobbiesAuth.POST("", hobbyAPI.AddHobbyToUser)            // Protected
			rHobbiesAuth.DELETE("/:id", hobbyAPI.DeleteHobbyFromUser) // Protected
		}

		// REDIS Playground - kv
		if gconfig.IsRedis() {
			// Redis connection from the pool
			conn := gdb.GetRedis()
			if conn == nil {
				return r, gdb.ErrRedisNotInitialized
			}

			kvRepo := repo.NewKeyValueRepo(conn)
			kvSrv := service.NewKeyValueService(kvRepo)
			kvAPI := handler.NewKeyValueAPI(kvSrv)

			rKV := v1.Group("kv")
			rKV.POST("", kvAPI.SetKeyValue)                   // Not protected
			rKV.GET("/:key", kvAPI.GetKeyValue)               // Not protected
			rKV.DELETE("/:key", kvAPI.DeleteKeyValue)         // Not protected
			rKV.POST("hash", kvAPI.SetHashKeyValue)           // Not protected
			rKV.GET("hash/:key", kvAPI.GetHashKeyValue)       // Not protected
			rKV.DELETE("hash/:key", kvAPI.DeleteHashKeyValue) // Not protected
		}

		// Mongo Playground - addresses
		if gconfig.IsMongo() {
			// MongoDB connection from the pool
			conn := gdb.GetMongo()
			if conn == nil {
				return r, gdb.ErrMongoNotInitialized
			}

			addressRepo := repo.NewAddressRepo(conn)
			addressSrv := service.NewAddressService(addressRepo)
			addressAPI := handler.NewAddressAPI(addressSrv)

			rAddress := v1.Group("addresses")
			rAddress.POST("", addressAPI.AddAddress)                 // Not protected
			rAddress.GET("", addressAPI.GetAddresses)                // Not protected
			rAddress.GET("/:id", addressAPI.GetAddress)              // Not protected
			rAddress.POST("filter", addressAPI.GetAddressesByFilter) // Not protected
			rAddress.PUT("", addressAPI.UpdateAddress)               // Not protected
			rAddress.DELETE("/:id", addressAPI.DeleteAddress)        // Not protected
		}

		// Playground - JWT
		if gconfig.IsJWT() {
			rTestJWT := v1.Group("test-jwt")
			rTestJWT.Use(gmiddleware.JWT())
			rTestJWT.Use(gservice.JWTBlacklistChecker())
			if gconfig.Is2FA() {
				rTestJWT.Use(gmiddleware.TwoFA(
					configure.Security.TwoFA.Status.On,
					configure.Security.TwoFA.Status.Off,
					configure.Security.TwoFA.Status.Verified,
				))
			}
			rTestJWT.GET("", handler.APIStatus) // Protected
		}

		// Playground - Basic Auth
		if gconfig.IsBasicAuth() {
			user := configure.Security.BasicAuth.Username
			pass := configure.Security.BasicAuth.Password
			rBasicAuth := v1.Group("basic-auth")
			rBasicAuth.Use(gin.BasicAuth(gin.Accounts{
				user: pass,
			}))
			rBasicAuth.GET("", handler.APIStatus) // Protected
		}

		// if you want to use clerk.com auth provider:
		// __session contains the JWT
		// clerk uses RS256 algorithm for JWT token generation
		// use the `sub` claim: c.GetString("sub") to get the user ID from JWT token
		// and build relation in the database
		rClerk := v1.Group("clerk")
		rClerk.Use(gmiddleware.JWT("__session"))
		rClerk.Use(gservice.JWTBlacklistChecker())
		rClerk.GET("", handler.APIStatus) // Protected
	}

	return r, nil
}
