package mail

import (
	"encoding/base64"
	"fmt"
	"net"
	"net/smtp"
	"net/url"
	"os"
)

const (
	verificationSubject = "Verifica tu correo - Aprendiendo con Otero Ediciones"
	resetSubject        = "Restablece tu contraseña - Aprendiendo con Otero Ediciones"
	changeSubject       = "Confirma el cambio de tu cuenta - Aprendiendo con Otero Ediciones"
)

// Sender is the outbound email contract. It is injectable so tests can capture
// verification and reset codes without a real SMTP server.
type Sender interface {
	SendVerificationEmail(toEmail, fullName, code string) error
	SendPasswordResetEmail(toEmail, fullName, code string) error
	SendAccountChangeEmail(toEmail, fullName, changeLabel, code string) error
}

// SMTPSender sends plain-text messages through the configured SMTP server.
type SMTPSender struct{}

type smtpConfig struct {
	host     string
	addr     string
	from     string
	password string
}

func loadSMTPConfig() (smtpConfig, error) {
	host := os.Getenv("SMTP_HOST")
	port := os.Getenv("SMTP_PORT")
	from := os.Getenv("EMAIL_FROM")
	password := os.Getenv("EMAIL_PASSWORD")

	if host == "" || from == "" || password == "" {
		return smtpConfig{}, fmt.Errorf("email configuration missing: SMTP_HOST, EMAIL_FROM and EMAIL_PASSWORD are required")
	}
	if port == "" {
		port = "587"
	}

	return smtpConfig{
		host:     host,
		addr:     net.JoinHostPort(host, port),
		from:     from,
		password: password,
	}, nil
}

func (SMTPSender) SendVerificationEmail(toEmail, fullName, code string) error {
	body := fmt.Sprintf(
		"Hola %s,\n\n"+
			"Tu código de verificación es: %s\n\n"+
			"Ingresa en https://www.aprendiendoconoteroediciones.com/verify?email=%s "+
			"y escribe el código. El código vence en 30 minutos.\n\n"+
			"Si no creaste una cuenta, puedes ignorar este mensaje.",
		fullName, code, url.QueryEscape(toEmail),
	)
	return sendPlainText(toEmail, verificationSubject, body)
}

func (SMTPSender) SendPasswordResetEmail(toEmail, fullName, code string) error {
	body := fmt.Sprintf(
		"Hola %s,\n\n"+
			"Recibimos una solicitud para restablecer tu contraseña.\n\n"+
			"Tu código de restablecimiento es: %s\n\n"+
			"Ingresa en https://www.aprendiendoconoteroediciones.com/reset-password?email=%s "+
			"y usa el código para elegir una nueva contraseña. El código vence en 30 minutos.\n\n"+
			"Si no solicitaste este cambio, ignora este mensaje.",
		fullName, code, url.QueryEscape(toEmail),
	)
	return sendPlainText(toEmail, resetSubject, body)
}

func (SMTPSender) SendAccountChangeEmail(toEmail, fullName, changeLabel, code string) error {
	body := fmt.Sprintf(
		"Hola %s,\n\n"+
			"Recibimos una solicitud para cambiar %s de tu cuenta.\n\n"+
			"Tu código de confirmación es: %s\n\n"+
			"Ingresa en https://www.aprendiendoconoteroediciones.com/settings "+
			"y usa el código para confirmar el cambio. El código vence en 15 minutos.\n\n"+
			"Si no solicitaste este cambio, ignora este mensaje y tu cuenta seguirá igual.",
		fullName, changeLabel, code,
	)
	return sendPlainText(toEmail, changeSubject, body)
}

func sendPlainText(toEmail, subject, body string) error {
	cfg, err := loadSMTPConfig()
	if err != nil {
		return err
	}

	utf8Subject := fmt.Sprintf("=?UTF-8?B?%s?=", base64.StdEncoding.EncodeToString([]byte(subject)))

	message := []byte("Subject: " + utf8Subject + "\r\n" +
		"To: " + toEmail + "\r\n" +
		"From: " + cfg.from + "\r\n" +
		"MIME-version: 1.0;\r\n" +
		"Content-Type: text/plain; charset=\"UTF-8\";\r\n" +
		"Content-Transfer-Encoding: 8bit;\r\n" +
		"\r\n" +
		body)

	auth := smtp.PlainAuth("", cfg.from, cfg.password, cfg.host)
	if err := smtp.SendMail(cfg.addr, auth, cfg.from, []string{toEmail}, message); err != nil {
		return fmt.Errorf("failed to send email: %w", err)
	}
	return nil
}
