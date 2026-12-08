//go:build linux

package store

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

// secretService speaks to the Secret Service API (org.freedesktop.secrets,
// the libsecret route ADR 0002 settled on) over D-Bus, without cgo. Each
// operation opens its own connection and a plain-algorithm session: the
// socket is the user's own, so plain sessions keep the pure-Go story.
type secretService struct{}

const (
	secretServiceName = "org.freedesktop.secrets"
	secretServicePath = dbus.ObjectPath("/org/freedesktop/secrets")
	defaultCollection = dbus.ObjectPath("/org/freedesktop/secrets/aliases/default")
	secretSchema      = "com.barats.keyline"
	profileAttribute  = "profile"
	promptTimeout     = 2 * time.Minute
)

func newOSStore() osStore { return secretService{} }

// dbusSecret marshals to the org.freedesktop.Secret struct "(oayays)".
type dbusSecret struct {
	Session     dbus.ObjectPath
	Parameters  []byte
	Value       []byte
	ContentType string
}

func (secretService) Set(id, password string) error {
	conn, service, closeConn, err := connect()
	if err != nil {
		return err
	}
	defer closeConn()

	session, err := openPlainSession(service)
	if err != nil {
		return err
	}
	collection := conn.Object(secretServiceName, defaultCollection)
	if err := checkCollection(collection); err != nil {
		return err
	}
	if err := unlock(conn, service, collection.Path()); err != nil {
		return err
	}

	properties := map[string]dbus.Variant{
		"org.freedesktop.Secret.Item.Label": dbus.MakeVariant("Keyline: " + id),
		"org.freedesktop.Secret.Item.Attributes": dbus.MakeVariant(map[string]string{
			"xdg:schema":     secretSchema,
			profileAttribute: id,
		}),
	}
	var item, prompt dbus.ObjectPath
	err = collection.Call("org.freedesktop.Secret.Collection.CreateItem", 0,
		properties, dbusSecret{Session: session, Value: []byte(password), ContentType: "text/plain"}, true).
		Store(&item, &prompt)
	return mapErr(err)
}

func (secretService) Get(id string) (string, error) {
	conn, service, closeConn, err := connect()
	if err != nil {
		return "", err
	}
	defer closeConn()

	session, err := openPlainSession(service)
	if err != nil {
		return "", err
	}
	items, err := search(service, id)
	if err != nil {
		return "", err
	}
	if err := unlock(conn, service, items...); err != nil {
		return "", err
	}
	var secret dbusSecret
	err = conn.Object(secretServiceName, items[0]).
		Call("org.freedesktop.Secret.Item.GetSecret", 0, session).Store(&secret)
	if err != nil {
		return "", mapErr(err)
	}
	return string(secret.Value), nil
}

func (secretService) Delete(id string) error {
	conn, service, closeConn, err := connect()
	if err != nil {
		return err
	}
	defer closeConn()

	items, err := search(service, id)
	if err != nil {
		return err
	}
	// Delete may reply with a prompt (older daemons) or nothing; both are
	// fine to ignore here.
	if err := conn.Object(secretServiceName, items[0]).
		Call("org.freedesktop.Secret.Item.Delete", 0).Err; err != nil {
		return mapErr(err)
	}
	return nil
}

// connect opens a session-bus connection to org.freedesktop.secrets.
func connect() (*dbus.Conn, dbus.BusObject, func(), error) {
	conn, err := dbus.SessionBus()
	if err != nil {
		return nil, nil, nil, fmt.Errorf("%w: d-bus session bus: %v", ErrUnsupported, err)
	}
	service := conn.Object(secretServiceName, secretServicePath)
	// The service only answers once we call it; a ping maps a missing
	// daemon to ErrUnsupported early.
	if err := service.Call("org.freedesktop.DBus.Peer.Ping", 0).Err; err != nil {
		_ = conn.Close()
		return nil, nil, nil, mapErr(err)
	}
	return conn, service, func() { _ = conn.Close() }, nil
}

// openPlainSession starts a plain-algorithm session and returns its path.
func openPlainSession(service dbus.BusObject) (dbus.ObjectPath, error) {
	var out dbus.Variant
	var session dbus.ObjectPath
	err := service.Call("org.freedesktop.Secret.Service.OpenSession", 0, "plain", dbus.MakeVariant("")).
		Store(&out, &session)
	if err != nil {
		return "", mapErr(err)
	}
	return session, nil
}

// search finds our item for id in the default collection.
func search(service dbus.BusObject, id string) ([]dbus.ObjectPath, error) {
	var items []dbus.ObjectPath
	err := service.Call("org.freedesktop.Secret.Service.SearchItems", 0,
		map[string]string{"xdg:schema": secretSchema, profileAttribute: id}).
		Store(&items)
	if err != nil {
		return nil, mapErr(err)
	}
	if len(items) == 0 {
		return nil, ErrNotFound
	}
	return items, nil
}

// checkCollection verifies the default-collection alias resolves.
func checkCollection(collection dbus.BusObject) error {
	var label string
	if err := collection.StoreProperty("org.freedesktop.Secret.Collection.Label", &label); err != nil {
		return mapErr(err)
	}
	return nil
}

// unlock asks the service to unlock the given objects, following the
// prompt when the daemon needs user interaction.
func unlock(conn *dbus.Conn, service dbus.BusObject, paths ...dbus.ObjectPath) error {
	if len(paths) == 0 {
		return nil
	}
	var unlocked []dbus.ObjectPath
	var prompt dbus.ObjectPath
	err := service.Call("org.freedesktop.Secret.Service.Unlock", 0, paths).Store(&unlocked, &prompt)
	if err != nil {
		return mapErr(err)
	}
	if prompt == "" || prompt == "/" {
		return nil
	}
	return awaitPrompt(conn, prompt)
}

func awaitPrompt(conn *dbus.Conn, prompt dbus.ObjectPath) error {
	signals := make(chan *dbus.Signal, 1)
	conn.Signal(signals)
	defer conn.RemoveSignal(signals)
	if err := conn.Object(secretServiceName, prompt).Call("org.freedesktop.Secret.Prompt.Prompt", 0, "").Err; err != nil {
		return mapErr(err)
	}
	select {
	case sig := <-signals:
		if len(sig.Body) > 0 {
			if dismissed, ok := sig.Body[0].(bool); ok && dismissed {
				return errors.New("store: unlock prompt was dismissed")
			}
		}
		return nil
	case <-time.After(promptTimeout):
		return errors.New("store: unlock prompt timed out")
	}
}

// mapErr folds D-Bus errors into the store's error vocabulary.
func mapErr(err error) error {
	if err == nil {
		return nil
	}
	if strings.Contains(err.Error(), "was not provided by any .service files") ||
		strings.Contains(err.Error(), "ServiceUnknown") {
		return ErrUnsupported
	}
	var dbusErr dbus.Error
	if errors.As(err, &dbusErr) {
		switch dbusErr.Name {
		case "org.freedesktop.DBus.Error.ServiceUnknown",
			"org.freedesktop.DBus.Error.UnknownObject",
			"org.freedesktop.DBus.Error.UnknownProperty",
			"org.freedesktop.DBus.Error.ObjectPathInUse":
			return ErrUnsupported
		case "org.freedesktop.Secret.Error.NoSuchObject":
			return ErrNotFound
		}
	}
	return err
}
