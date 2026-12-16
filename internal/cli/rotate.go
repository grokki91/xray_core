package cli

import (
	"flag"
	"fmt"
)

// rotateWord — слово подтверждения `xm rotate-keys` (interfaces.md §1).
const rotateWord = "rotate"

func rotateFlags(fs *flag.FlagSet) {
	fs.Bool("yes", false, "не спрашивать слово подтверждения")
}

func runRotateKeys(e Env, fs *flag.FlagSet, _ []string, _ bool) int {
	if fs.Lookup("yes").Value.String() != "true" {
		fmt.Fprintf(e.Stderr, "Ключ REALITY и shortId всех профилей будут заменены: прежние ссылки перестанут подключаться, "+
			"каждому клиенту нужна новая ссылка.\nДля подтверждения введите %s: ", rotateWord)
		if !confirmed(e.Stdin, rotateWord) {
			fmt.Fprintln(e.Stderr, "\nxm: подтверждение не получено, ничего не изменено")
			return exitUsage
		}
	}
	if err := e.App.RotateKeys(e.Ctx); err != nil {
		return fail(e, false, err)
	}
	fmt.Fprintln(e.Stdout, "Ключи сменены, служба проверена. Прежние ссылки, в том числе удалённых профилей, больше не проходят "+
		"рукопожатие REALITY. Профили остались; новые ссылки и QR — xm show <имя>, список профилей — xm list.")
	return exitOK
}
