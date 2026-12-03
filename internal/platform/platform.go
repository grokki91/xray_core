// Пакет platform — порт к системе и единственное место побочных эффектов: процессы, файлы,
// часы, загрузка по HTTPS (дальше — systemd, пользователи, остальная сеть). Две реализации: настоящая (New) и поддельная
// (NewFake) для тестов уровня L2; общий тест проверяет, что они ведут себя одинаково.
package platform

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/netip"
	"time"
)

// Platform — порт целиком.
type Platform interface {
	// Exec запускает программу из закрытого списка без оболочки. Ненулевой код выхода — не
	// ошибка: он в Result.ExitCode. Контекст обязан нести срок.
	Exec(ctx context.Context, c Command) (Result, error)
	// Start запускает программу из закрытого списка в фоне — правила Exec: без оболочки, свои
	// группа процессов и окружение, срок в контексте обязателен; вывод отбрасывается, Stdin
	// подаётся целиком и закрывается. Процесс завершается по сроку контекста или Process.Stop.
	Start(ctx context.Context, c Command) (Process, error)
	// Stream запускает программу из закрытого списка по правилам Exec и отдаёт stdout потоком:
	// для вывода без предела и без конца (journalctl -f). Срок в контексте обязателен.
	Stream(ctx context.Context, c Command) (io.ReadCloser, error)
	FS() FS
	Net() Net
	Users() Users
	Systemd() Systemd
	Journal() Journal
	Clock() Clock
}

// Command — запуск программы. Program — имя из закрытого списка, а не путь; ввод владельца —
// только отдельным элементом Args; секрет — только через Stdin. Version — только у xray: путь
// строится из неё (ADR-0019).
type Command struct {
	Program string
	Version string
	Args    []string
	Stdin   []byte
}

// Process — запущенный в фоне процесс.
type Process interface {
	// Done закрывается, когда процесс завершился — сам, по сроку контекста или по Stop.
	Done() <-chan struct{}
	// Stop убивает группу процессов и ждёт выхода; повторный вызов безопасен. Потомки, пережившие
	// главный процесс, не убиваются: у программ закрытого списка их нет.
	Stop()
}

// XMNext — новый бинарник xm на время `xm update --self` (ADR-0045): программа закрытого
// списка с путём XMNextPath; кладёт и сверяет его update.
const (
	XMNext     = "xm-next"
	XMNextPath = "/usr/local/lib/xm/xm.next"
)

// CoreDir — каталог версий Xray: <CoreDir>/<версия>/xray и ссылка <CoreDir>/current
// (docs/architecture/data-model.md §1).
const CoreDir = "/usr/local/lib/xm/core"

// DiskUsage — место файловой системы в байтах: Avail — доступно без резерва root.
type DiskUsage struct {
	Avail, Total uint64
}

// Result — итог завершившегося процесса.
type Result struct {
	ExitCode       int
	Stdout, Stderr []byte
}

// FS — файлы. Пути только абсолютные и очищенные; символические ссылки на пути не допускаются.
type FS interface {
	ReadFile(path string) ([]byte, error)
	// WriteFile пишет атомарно: временный файл в том же каталоге сразу с правами perm и
	// владельцем owner, fsync, rename, fsync каталога. Читатель видит старый или новый файл.
	WriteFile(path string, data []byte, perm fs.FileMode, owner Owner) error
	// Mkdir создаёт каталог с правами и владельцем; существующий каталог не меняет.
	Mkdir(path string, perm fs.FileMode, owner Owner) error
	// Remove удаляет обычный файл или сокет Unix; ссылка на пути или на месте файла, каталог — ошибка.
	// Принадлежность пути манифесту (docs/architecture/data-model.md §1) проверяет вызывающий.
	Remove(path string) error
	// RemoveTree удаляет path со всем содержимым: ссылки внутри удаляются как записи, по ним не
	// переходит; ссылка на пути или на месте path — ErrSymlink; нет path — не ошибка. Путь — не
	// короче двух элементов (ErrPath). Принадлежность манифесту проверяет вызывающий.
	RemoveTree(path string) error
	// ReadDir возвращает имена записей каталога по возрастанию; нет каталога — ErrNotFound.
	ReadDir(path string) ([]string, error)
	// Usage — место файловой системы, на которой лежит path (statfs): доступно
	// непривилегированному процессу и всего, в байтах. Правила путей — как у ReadFile.
	Usage(path string) (DiskUsage, error)
	// Symlink атомарно ставит на path ссылку на target: временная ссылка в том же каталоге и
	// rename. target — одно имя в том же каталоге (без «/», не «.» и «..»), иначе ErrPath;
	// каталог на месте path не заменяется.
	Symlink(path, target string) error
	// Readlink возвращает цель ссылки path; не ссылка — ошибка, нет файла — ErrNotFound.
	Readlink(path string) (string, error)
	// Lock берёт межпроцессную исключительную блокировку файла path (создаёт его с 0600) и ждёт
	// её до конца срока ctx.
	Lock(ctx context.Context, path string) (unlock func(), err error)
}

// Users — системные пользователи; xm создаёт только ServiceUser.
type Users interface {
	// Ensure возвращает владельца пользователя name; нет такого — создаёт системного без
	// оболочки и домашнего каталога (группа с тем же именем). Допустимо только ServiceUser,
	// иначе ErrName. Контекст обязан нести срок.
	Ensure(ctx context.Context, name string) (Owner, error)
	// Remove удаляет пользователя name и его группу; нет такого — не ошибка. Допустимо только
	// ServiceUser, иначе ErrName. Контекст обязан нести срок.
	Remove(ctx context.Context, name string) error
	// Effective — владелец процесса xm (эффективные uid и gid): по нему server проверяет root.
	Effective() Owner
}

// Owner — числовые идентификаторы владельца. Имена разрешает Users.
type Owner struct {
	UID, GID int
}

// Root — владелец root:root.
func Root() Owner { return Owner{} }

// Net — сеть: загрузка по HTTPS, слушаемые порты, адреса интерфейсов, проверка TLS узла.
type Net interface {
	// Get возвращает тело ответа 200 на GET. Адрес и каждое перенаправление — только https и
	// узел (с портом, если он есть в адресе) из r.Hosts, иначе ErrURL; тело больше r.Max —
	// ErrTooLarge; не больше 5 перенаправлений; прокси — из окружения (HTTPS_PROXY), как у
	// http.DefaultTransport: список сверяется с узлом назначения, TLS — до него; контекст
	// обязан нести срок. Непустой r.Token — заголовок Authorization: Bearer только у первого
	// запроса. Непустой r.Proxy — путь сокета Unix с HTTP-прокси (CONNECT): запрос идёт через
	// него, окружение не действует; путь не абсолютный или не очищенный — ErrPath. Ответ с кодом,
	// не равным r.Status (по умолчанию 200), — ошибка.
	Get(ctx context.Context, r Request) ([]byte, error)
	// Listening сообщает, слушает ли хост TCP-порт на любом адресе (IPv4 или IPv6): по таблицам
	// сокетов ядра, без соединения. Новых портов не открывает.
	Listening(ctx context.Context, port int) (bool, error)
	// ListeningFamilies — на каких семействах хост слушает TCP-порт: запись /proc/net/tcp —
	// IPv4; запись tcp6 на адресе вида ::ffff:a.b.c.d — IPv4; на `::` — оба семейства (сокет
	// Go на любом адресе двойной: IPV6_V6ONLY=0; флаг сокета таблицы не показывают); иная — IPv6.
	ListeningFamilies(ctx context.Context, port int) (Families, error)
	// Connect — одно TCP-соединение к addr, закрываемое сразу после установления: данных не
	// шлёт, прокси окружения не действует. Адрес — закрытый список потребителя; недопустимые
	// адрес или порт — ErrURL; контекст обязан нести срок.
	Connect(ctx context.Context, addr netip.AddrPort) error
	// DefaultRoutes — по каким семействам у хоста есть маршрут по умолчанию: действующая (флаг
	// RTF_UP) запись 0.0.0.0/0 в /proc/net/route и ::/0 в /proc/net/ipv6_route, кроме
	// маршрутов-отказов (RTF_REJECT) и петли; нет таблицы IPv6 — IPv6 нет. Соединений не открывает.
	DefaultRoutes(ctx context.Context) (Families, error)
	// Addrs — адреса интерфейсов хоста (IPv4 и IPv6) без отбора: что из них публичное, решает
	// потребитель. Соединений не открывает.
	Addrs(ctx context.Context) ([]IfAddr, error)
	// TLSProbe — одно TLS-соединение к r.Host:r.Port на первый адрес имени, допустимый по r.Allow
	// (нет такого — ErrNotAllowed, соединения нет): TLS 1.3, ALPN h2,
	// группа только X25519MLKEM768; после рукопожатия — только HEAD / (ADR-0040). Цепочка
	// проверяется на имя системным пулом, итог — в TLSInfo.CertErr; провал соединения или
	// рукопожатия — ошибка. Недопустимые узел или порт — ErrURL; контекст обязан нести срок.
	TLSProbe(ctx context.Context, r TLSRequest) (TLSInfo, error)
	// Listen открывает входящий TCP-слушатель для xm ui (ADR-0049) только на 127.0.0.1: иной
	// адрес, включая ::1 и ::ffff:127.0.0.1, — ErrNotLoopback без сокета (ADR-0007). Порт 0 —
	// порт выбирает ядро; занятый порт — ошибка. ctx ограничивает только открытие; закрывает
	// слушатель вызывающий. Поддельная реализация открывает тот же настоящий сокет на петле.
	Listen(ctx context.Context, addr netip.AddrPort) (net.Listener, error)
}

// Families — семейства адресов, на которых слушается порт.
type Families struct{ IPv4, IPv6 bool }

// IfAddr — адрес интерфейса.
type IfAddr struct {
	Iface string
	Addr  netip.Addr
}

// Request — загрузка: адрес, закрытый список узлов потребителя и предел тела в байтах.
// Token — токен Bearer: уходит только в первый запрос, в перенаправления — нет (ADR-0031);
// формат проверяет потребитель. Proxy и Status — ADR-0032.
type Request struct {
	URL    string
	Hosts  []string
	Max    int64
	Token  string
	Proxy  string
	Status int
}

// Clock — время.
type Clock interface {
	Now() time.Time
	// Sleep ждёт d или конца ctx; при отмене возвращает ошибку контекста.
	Sleep(ctx context.Context, d time.Duration) error
}

var (
	ErrProgram  = errors.New("программа не из закрытого списка")
	ErrURL      = errors.New("адрес не https или узел не из закрытого списка")
	ErrTooLarge = errors.New("тело ответа больше предела")
	ErrDeadline = errors.New("у операции нет срока: контекст без дедлайна")
	ErrPath     = errors.New("путь не абсолютный или не очищенный")
	ErrSymlink  = errors.New("на пути символическая ссылка")
	ErrName     = errors.New("недопустимое имя пользователя")
	ErrNotFound = fs.ErrNotExist
	// ErrNotLoopback — слушатель запрошен не на 127.0.0.1.
	ErrNotLoopback = errors.New("слушатель допускается только на 127.0.0.1")
)
