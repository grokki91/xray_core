package store

import "time"

// State — содержимое /etc/xm/state.json, источник правды об установке
// (docs/architecture/data-model.md §2). Новое поле или смена смысла — новая версия схемы и
// миграция в migrations.
type State struct {
	SchemaVersion int       `json:"schema_version"`
	Server        Server    `json:"server"`
	Inbounds      []Inbound `json:"inbounds"`
	Profiles      []Profile `json:"profiles"`
	Selftest      Selftest  `json:"selftest"`
	DNS           DNS       `json:"dns"`
	Firewall      Firewall  `json:"firewall"`
	Core          Core      `json:"core"`
	XM            XM        `json:"xm"`
	Applied       Applied   `json:"applied"`
}

type Server struct {
	Addresses Addresses `json:"addresses"`
	Port      int       `json:"port"`
}

type Addresses struct {
	IPv4   string `json:"ipv4"`
	IPv6   string `json:"ipv6"`
	Domain string `json:"domain"`
}

// Inbound — входящий по пресету; в MVP ровно один.
type Inbound struct {
	Preset  string            `json:"preset"`
	Reality Reality           `json:"reality"`
	Params  map[string]string `json:"params"`
}

type Reality struct {
	Target      string   `json:"target"`
	ServerNames []string `json:"server_names"`
	PrivateKey  string   `json:"private_key"`
	PublicKey   string   `json:"public_key"`
}

// Profile — пользователь сервера, присутствует во всех входящих. ShortID — свой shortId REALITY
// (ADR-0054): shortIds сервера выводятся из профилей и самопроверки, поэтому удаление профиля
// снимает и его shortId. Профили до схемы 5 делят прежний общий shortId.
type Profile struct {
	Name    string    `json:"name"`
	ID      string    `json:"id"`
	ShortID string    `json:"short_id"`
	Created time.Time `json:"created"`
	Enabled bool      `json:"enabled"`
}

// Selftest — служебный клиент самопроверки (ADR-0032): не профиль, в списки и экспорт не
// попадает. Пустой id — клиента ещё нет; его создаёт транзакция app.
// ShortID — его shortId (ADR-0054); пустой — создаёт транзакция app, как id.
type Selftest struct {
	ID      string `json:"id"`
	ShortID string `json:"short_id"`
}

// Firewall — что xm изменил в фаерволе (ADR-0041). UFWRule — правило «allow порт/tcp» поставил
// xm: только такое правило он снимает при откате и удалении; чужое правило с тем же портом — нет.
type Firewall struct {
	UFWRule bool `json:"ufw_rule"`
}

type DNS struct {
	DoH      []string `json:"doh"`
	Strategy string   `json:"strategy"`
}

type Core struct {
	Version  string `json:"version"`
	Previous string `json:"previous"`
	Hold     bool   `json:"hold"`
}

// XM — версии самого xm (ADR-0045): Version — применившая последнюю транзакцию; Previous —
// версия до последнего `xm update --self`, её бинарник — /usr/local/bin/xm.previous.
type XM struct {
	Version  string `json:"version"`
	Previous string `json:"previous"`
}

// Applied — что последним применено к Xray: сравнение суммы с файлом выявляет дрейф.
type Applied struct {
	ConfigSHA256 string    `json:"config_sha256"`
	At           time.Time `json:"at"`
}
