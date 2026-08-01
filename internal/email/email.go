package email

import (
	"bytes"
	"crypto/tls"
	"embed"
	"html/template"
	"log"

	"github.com/jmaaarcus/forum/internal/config"
	"github.com/jmaaarcus/forum/internal/models"
	"gopkg.in/gomail.v2"
)

type EmailContext struct {
	Name string
	Otp  *uint32
}

type EmailType struct {
	Name    string
	Subject string
	HasOtp  bool
	Otp     *uint32
}

//go:embed templates/*.html
var templateFiles embed.FS

var (
	cfg                = config.GetConfig()
	EmailAuthEnabled   = cfg.EmailAuthEnabled
	MailSenderEmail    = cfg.MailSenderEmail
	MailSenderHost     = cfg.MailSenderHost
	MailSenderPort     = cfg.MailSenderPort
	MailSenderPassword = cfg.MailSenderPassword
)

var emailTypes = map[string]EmailType{
	"welcome": {
		Name:    "welcome.html",
		Subject: "Account verified",
		HasOtp:  false,
		Otp:     nil,
	},
	"activate": {
		Name:    "email-activation.html",
		Subject: "Activate your account",
		HasOtp:  true,
		Otp:     nil,
	},
	"reset": {
		Name:    "password-reset.html",
		Subject: "Reset your password",
		HasOtp:  true,
		Otp:     nil,
	},
	"reset-success": {
		Name:    "password-reset-success.html",
		Subject: "Password reset successfully",
		HasOtp:  false,
		Otp:     nil,
	},
}

func SortEmail(emailType string, code *uint32) EmailType {
	data := emailTypes[emailType]
	data.Name = "templates/" + data.Name

	if data.HasOtp {
		data.Otp = code
	}

	return data
}

func SendEmail(user *models.User, emailType string, code *uint32) {
	if !EmailAuthEnabled {
		return
	}

	emailData := SortEmail(emailType, code)
	templateFile := emailData.Name
	subject := emailData.Subject
	// create a context with dynamic data
	data := EmailContext{
		Name: user.FirstName,
	}

	if emailData.HasOtp {
		code := emailData.Otp
		data.Otp = code
	}

	htmlContent, err := templateFiles.ReadFile(templateFile)
	if err != nil {
		log.Printf("read email template: %v", err)
		return
	}

	// create a new template from the HTML file content
	tmpl, err := template.New("email_template").Parse(string(htmlContent))

	if err != nil {
		log.Printf("parse email template: %v", err)
		return
	}

	// execute the template with the context and set it as the body of the email
	var bodyContent bytes.Buffer

	if err := tmpl.Execute(&bodyContent, data); err != nil {
		log.Printf("execute email template: %v", err)
		return
	}

	m := gomail.NewMessage()
	m.SetHeader("From", MailSenderEmail)
	m.SetHeader("To", user.Email)
	m.SetHeader("Subject", subject)
	m.SetBody("text/html", bodyContent.String())
	d := gomail.NewDialer(MailSenderHost, MailSenderPort, MailSenderEmail, MailSenderPassword)
	d.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12, ServerName: MailSenderHost}

	if err := d.DialAndSend(m); err != nil {
		log.Printf("send email: %v", err)
	}
}
