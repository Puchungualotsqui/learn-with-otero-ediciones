package mail

import (
	"encoding/base64"
	"fmt"
	"net"
	"net/smtp"
	"os"
)

const (
	registeredSubject = "Bienvenido a Aprendiendo con Otero Ediciones"
	rememberSubject   = "Recuperación de contraseña - Otero Ediciones"
)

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

// SendWelcomeEmail sends the initial registration email.
func SendWelcomeEmail(toEmail, username, fullName, password string) error {
	cfg, err := loadSMTPConfig()
	if err != nil {
		return err
	}

	utf8Subject := fmt.Sprintf("=?UTF-8?B?%s?=", base64.StdEncoding.EncodeToString([]byte(registeredSubject)))

	body := fmt.Sprintf(
		"Hola %s,\n\nTu cuenta en nuestra plataforma ha sido creada con éxito.\n\n"+
			"Usuario: %s\n"+
			"Password: %s\n\n"+
			"Puedes ingresar aquí: https://www.aprendiendoconoteroediciones.com/login",
		fullName, username, password,
	)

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
		return fmt.Errorf("failed to send welcome email: %w", err)
	}

	return nil
}

func SendRememberPasswordEmail(toEmail, username, fullName, plainPassword string) error {
	cfg, err := loadSMTPConfig()
	if err != nil {
		return err
	}

	utf8Subject := fmt.Sprintf("=?UTF-8?B?%s?=", base64.StdEncoding.EncodeToString([]byte(rememberSubject)))

	body := fmt.Sprintf(
		"Hola %s,\n\nHas solicitado recordar tus credenciales para acceder a la plataforma.\n\n"+
			"Usuario: %s\n"+
			"Contraseña: %s\n\n"+
			"Puedes iniciar sesión aquí: https://www.aprendiendoconoteroediciones.com/login",
		fullName, username, plainPassword,
	)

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
		return fmt.Errorf("error al enviar correo: %w", err)
	}

	return nil
}
