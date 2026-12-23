package handlers

import (
	"errors"
	"net/http"
	"strings"

	"DomainManager/database"
	"DomainManager/models"
	"DomainManager/services"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// ---------- third-party account binding ----------
// A logged-in user can bind OauthGo/Rainbow identities to their local account
// from the profile page. Binding uses the same state cookie/store and callback
// route as login (/api/auth/oauth/callback), distinguished by purpose="bind".

// OauthGoBindings lists the current user's third-party bindings.
// GET /api/auth/oauth/bindings (auth)
func OauthGoBindings(c *gin.Context) {
	userID := c.MustGet("user_id").(uint)

	var bindings []models.UserOAuthBinding
	if err := database.DB.Where("user_id = ?", userID).Order("created_at DESC").Find(&bindings).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list bindings"})
		return
	}
	if bindings == nil {
		bindings = []models.UserOAuthBinding{}
	}
	c.JSON(http.StatusOK, gin.H{"data": bindings})
}

// OauthGoBindStart starts a third-party binding and returns the authorization URL.
// POST /api/auth/oauth/bind (auth) {"type": "qq"}
func OauthGoBindStart(c *gin.Context) {
	userID := c.MustGet("user_id").(uint)

	var req struct {
		Type string `json:"type" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "type is required"})
		return
	}
	if !services.ActiveOauthEnabled() {
		c.JSON(http.StatusBadRequest, gin.H{"error": "第三方登录未配置，无法绑定账号"})
		return
	}
	if !oauthTypeAllowed(req.Type) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "该登录渠道未启用"})
		return
	}
	redirectURI := activeOauthRedirectURI()
	if !redirectURIHasHost(redirectURI) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请先在系统设置中填写完整的回调地址"})
		return
	}
	state := issueOauthState("bind", req.Type, userID)
	if state == "" {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to start binding"})
		return
	}
	setOauthStateCookie(c, state)

	loginURL, err := services.ActiveOauthLoginURL(req.Type, redirectURI, state)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"url": loginURL, "type": req.Type})
}

func finishOauthBind(c *gin.Context, userID uint, loginType, code string) {
	redirect := func(status string) {
		c.Redirect(http.StatusFound, "/profile?oauth_bind="+status)
	}
	if loginType == "" || code == "" {
		redirect("error")
		return
	}

	info, err := services.ActiveOauthUserInfo(loginType, code)
	if err != nil {
		redirect("error")
		return
	}

	var user models.User
	if err := database.DB.First(&user, userID).Error; err != nil {
		redirect("error")
		return
	}

	// The identity must not belong to another user.
	var existing models.UserOAuthBinding
	if err := database.DB.Where("provider = ? AND openid = ?", info.Type, info.OpenID).First(&existing).Error; err == nil {
		if existing.UserID != userID {
			var owner models.User
			ownerErr := database.DB.First(&owner, existing.UserID).Error
			if ownerErr == nil {
				redirect("duplicate")
				return
			}
			if !errors.Is(ownerErr, gorm.ErrRecordNotFound) {
				redirect("error")
				return
			}
			if delErr := database.DB.Delete(&existing).Error; delErr != nil {
				redirect("error")
				return
			}
		}
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		redirect("error")
		return
	}

	if err := upsertOauthBinding(userID, info); err != nil {
		if strings.Contains(err.Error(), "已绑定其他用户") {
			redirect("duplicate")
			return
		}
		redirect("error")
		return
	}
	refreshUserProfile(&user, info)

	redirect("success")
}

// OauthGoUnbind removes a third-party binding.
// DELETE /api/auth/oauth/bind/:provider (auth)
func OauthGoUnbind(c *gin.Context) {
	userID := c.MustGet("user_id").(uint)
	provider := c.Param("provider")
	if provider == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "provider is required"})
		return
	}

	var binding models.UserOAuthBinding
	if err := database.DB.Where("user_id = ? AND provider = ?", userID, provider).First(&binding).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "未找到该第三方绑定"})
		return
	}
	if err := database.DB.Delete(&binding).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to unbind"})
		return
	}

	// Clear the legacy user columns only if they point at this exact binding.
	var user models.User
	if err := database.DB.First(&user, userID).Error; err == nil &&
		user.OauthProvider == binding.Provider &&
		(user.OauthOpenID == "" || user.OauthOpenID == binding.OpenID) {
		user.OauthProvider = ""
		user.OauthOpenID = ""
		user.OauthAvatar = ""
		database.DB.Save(&user)
	}

	c.JSON(http.StatusOK, gin.H{"message": "unbound"})
}
