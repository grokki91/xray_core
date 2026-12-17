package app

import (
	"context"
	"errors"

	"github.com/grokki91/xray_core/internal/store"
)

// RotateKeys меняет ключ REALITY, служебный shortId и shortId каждого профиля одной транзакцией
// (A11): прежние ссылки, в том числе удалённых профилей и профилей до схемы 5 с общим shortId,
// перестают проходить REALITY. Профили и их идентификаторы остаются; ссылки — новые. Новые
// значения вносит в редактор сама транзакция — до отрисовки и журнала.
func (a *App) RotateKeys(ctx context.Context) error {
	if err := a.needRoot(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, profileTimeout)
	defer cancel()
	keys, err := a.s.Security.NewRealityKeys(ctx)
	if err != nil {
		return err
	}
	return a.Apply(ctx, Change{Reason: "rotate-keys", Edit: func(st store.State) (store.State, error) {
		// Все shortId — новые и разные: совпадение — сбой источника случайности, иначе удаление
		// одного профиля не сняло бы shortId другого.
		seen := map[string]bool{}
		for _, p := range st.Profiles {
			seen[p.ShortID] = true
		}
		for _, in := range st.Inbounds {
			for _, id := range in.Reality.ShortIDs {
				seen[id] = true
			}
		}
		fresh := func() (string, error) {
			id, err := a.s.Security.NewShortID()
			if err != nil {
				return "", err
			}
			if seen[id] {
				return "", errors.New("shortId: повтор значения, источник случайности неисправен")
			}
			seen[id] = true
			return id, nil
		}
		// Ключ у входящих один: профиль присутствует во всех входящих (data-model.md §2).
		inbounds := make([]store.Inbound, len(st.Inbounds))
		for i, in := range st.Inbounds {
			service, err := fresh()
			if err != nil {
				return st, err
			}
			in.Reality.PrivateKey, in.Reality.PublicKey, in.Reality.ShortIDs = keys.Private, keys.Public, []string{service}
			inbounds[i] = in
		}
		st.Inbounds = inbounds
		var err error
		profiles := make([]store.Profile, len(st.Profiles))
		for i, p := range st.Profiles {
			if p.ShortID, err = fresh(); err != nil {
				return st, err
			}
			profiles[i] = p
		}
		st.Profiles = profiles
		return st, nil
	}})
}
