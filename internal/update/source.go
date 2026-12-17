// Пакет update — источник релизов Xray-core и (фаза 5) план обновления. Порядок проверки —
// docs/operations/updates.md §1, §3; решение — ADR-0009.
package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/grokki91/xray_core/internal/platform"
)

// Закрытый список узлов (docs/dev/dependencies.md §5): API, страница релизов и узел раздачи
// файлов, на который она перенаправляет.
const (
	hostAPI    = "api.github.com"
	hostGitHub = "github.com"
	hostAssets = "release-assets.githubusercontent.com"

	latestURL   = "https://" + hostAPI + "/repos/XTLS/Xray-core/releases/latest"
	tagURL      = "https://" + hostAPI + "/repos/XTLS/Xray-core/releases/tags/"
	downloadURL = "https://" + hostGitHub + "/XTLS/Xray-core/releases/download/"
)

var (
	apiHosts      = []string{hostAPI}
	downloadHosts = []string{hostGitHub, hostAssets}
)

// Пределы загрузки. Архив читается из кэша через platform.FS, поэтому его предел — предел
// ReadFile.
const (
	maxRelease = 4 << 20
	maxArchive = platform.MaxFileSize
)

// Каталоги кэша — docs/architecture/data-model.md §1.
const (
	dataDir  = "/var/lib/xm"
	cacheDir = dataDir + "/cache"
)

// Arch — архитектура машины. Поддерживается только amd64 (docs/compatibility.md §1).
type Arch string

const ArchAMD64 Arch = "amd64"

// assetName — имя архива релиза для архитектуры.
func assetName(a Arch) (string, error) {
	if a != ArchAMD64 {
		return "", fmt.Errorf("архитектура %q не поддерживается", a)
	}
	return "Xray-linux-64.zip", nil
}

// Release — стабильный релиз: тег.
type Release struct {
	Tag string
}

// Version — версия без «v», как её называет `xray version`.
func (r Release) Version() string { return strings.TrimPrefix(r.Tag, "v") }

// Archive — архив релиза, сверенный с закреплённой суммой.
type Archive struct {
	Data []byte
}

// ErrNotPinned — версии нет в списке закреплённых этой версии xm (ADR-0055).
var ErrNotPinned = errors.New("версии Xray нет в списке проверенных этой версии xm: новая версия Xray — с выпуском xm")

// ErrIntegrity — суммы не совпали: архив не используется.
var ErrIntegrity = errors.New("целостность архива не подтверждена")

// TokenEnv — переменная окружения с необязательным токеном API GitHub (ADR-0031): без неё
// лимит запросов к API делят все клиенты с тем же внешним адресом.
const TokenEnv = "XM_GITHUB_TOKEN"

// tokenRe — формат токена: символы токенов GitHub, в том числе JWT установки приложения и
// GITHUB_TOKEN (около 520 символов, с «.» и «-»; docs/compatibility.md §2). Короче 40 символов
// токенов нет, а короткое значение редактор заменял бы во всём выводе; верхняя граница —
// предел ввода, не длина токена.
var tokenRe = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// ValidToken сообщает, подходит ли значение TokenEnv под формат: 40–4096 символов tokenRe
// (длину RE2 повтором больше 1000 не задаёт).
func ValidToken(s string) bool { return len(s) >= 40 && len(s) <= 4096 && tokenRe.MatchString(s) }

// GitHub — единственная реализация источника: релизы XTLS/Xray-core.
type GitHub struct {
	p     platform.Platform
	token string            // пусто — запросы без токена
	pins  map[string]string // версия → SHA-256 архива linux-64 (ADR-0055)
}

// NewGitHub — источник с закреплёнными суммами этой версии xm; token — значение TokenEnv, формат
// проверяет Latest.
func NewGitHub(p platform.Platform, token string) *GitHub {
	return &GitHub{p: p, token: token, pins: pinned()}
}

var hexRe = regexp.MustCompile(`^[0-9a-f]+$`)

// validTag — тег вида vN.N.N; правило версии — platform.ValidVersion.
func validTag(tag string) bool {
	v, ok := strings.CutPrefix(tag, "v")
	return ok && platform.ValidVersion(v)
}

// Latest возвращает последний стабильный релиз.
func (g *GitHub) Latest(ctx context.Context) (Release, error) {
	return g.release(ctx, latestURL, "последний релиз")
}

// Tag возвращает стабильный релиз с тегом "v"+версия; версия не N.N.N — ошибка до сети.
func (g *GitHub) Tag(ctx context.Context, version string) (Release, error) {
	what := "релиз v" + version
	if !platform.ValidVersion(version) {
		return Release{}, fmt.Errorf("%s: версия не вида N.N.N", what)
	}
	r, err := g.release(ctx, tagURL+"v"+version, what)
	if err == nil && r.Version() != version {
		return Release{}, fmt.Errorf("%s: API вернул тег %q", what, r.Tag)
	}
	return r, err
}

// release запрашивает и разбирает один релиз; предварительный и черновик — ошибка.
func (g *GitHub) release(ctx context.Context, url, what string) (Release, error) {
	return fetchRelease(ctx, g.p, g.token, url, what)
}

// fetchRelease — общий для релизов Xray и xm (ADR-0045) запрос к API.
func fetchRelease(ctx context.Context, p platform.Platform, token, url, what string) (Release, error) {
	if token != "" && !ValidToken(token) {
		return Release{}, fmt.Errorf("%s: %s: допустимы 40–4096 символов A-Z, a-z, 0-9, «.», «-», «_»", what, TokenEnv)
	}
	body, err := p.Net().Get(ctx, platform.Request{URL: url, Hosts: apiHosts, Max: maxRelease, Token: token})
	if err != nil {
		return Release{}, fmt.Errorf("%s: %w", what, err)
	}
	var resp struct {
		Tag        string `json:"tag_name"`
		Prerelease bool   `json:"prerelease"`
		Draft      bool   `json:"draft"`
		Assets     []struct {
			Name string `json:"name"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return Release{}, fmt.Errorf("%s: ответ API не разобран: %w", what, err)
	}
	if !validTag(resp.Tag) {
		return Release{}, fmt.Errorf("%s: тег %q не вида vX.Y.Z", what, resp.Tag)
	}
	if resp.Prerelease || resp.Draft {
		return Release{}, fmt.Errorf("%s: %s не стабильный", what, resp.Tag)
	}
	return Release{Tag: resp.Tag}, nil
}

// Fetch возвращает архив релиза для архитектуры, сверенный с закреплённой суммой этой версии xm
// (ADR-0055): версии вне списка не ставятся. Архив берётся из кэша, если проходит сверку, иначе
// скачивается и кладётся в кэш.
func (g *GitHub) Fetch(ctx context.Context, r Release, a Arch) (Archive, error) {
	if !validTag(r.Tag) {
		return Archive{}, fmt.Errorf("релиз: тег %q не вида vX.Y.Z", r.Tag)
	}
	name, err := assetName(a)
	if err != nil {
		return Archive{}, err
	}
	sum, ok := g.pins[r.Version()]
	if !ok {
		return Archive{}, fmt.Errorf("%s: %w", r.Tag, ErrNotPinned)
	}
	url := downloadURL + r.Tag + "/" + name

	cached := cacheDir + "/" + r.Tag + "-" + name
	data, err := g.p.FS().ReadFile(cached)
	if err == nil && verify(data, sum) == nil {
		return Archive{Data: data}, nil
	}
	// Нет в кэше, не читается или не прошёл сверку: тот же путь, что при первой загрузке.
	// Ссылку или каталог на месте файла WriteFile ниже отвергнет.
	data, err = g.p.Net().Get(ctx, platform.Request{URL: url, Hosts: downloadHosts, Max: maxArchive})
	if err != nil {
		return Archive{}, fmt.Errorf("%s %s: %w", r.Tag, name, err)
	}
	if err := verify(data, sum); err != nil {
		return Archive{}, fmt.Errorf("%s %s: %w", r.Tag, name, err)
	}
	if err := g.ensureCache(); err != nil {
		return Archive{}, err
	}
	if err := g.p.FS().WriteFile(cached, data, 0o600, platform.Root()); err != nil {
		return Archive{}, fmt.Errorf("кэш: %w", err)
	}
	return Archive{Data: data}, nil
}

// ensureCache создаёт каталоги кэша по манифесту (data-model.md §1): загрузка идёт до
// security.EnsureBaseline (overview.md §6); существующие с другими правами — ошибка.
func (g *GitHub) ensureCache() error {
	for _, dir := range []string{dataDir, cacheDir} {
		if err := g.p.FS().Mkdir(dir, 0o700, platform.Root()); err != nil {
			return fmt.Errorf("кэш: %w", err)
		}
	}
	return nil
}

// verify сверяет SHA-256 данных с закреплённой суммой.
func verify(data []byte, sum string) error {
	got := sha256.Sum256(data)
	if hex.EncodeToString(got[:]) != sum {
		return ErrIntegrity
	}
	return nil
}
