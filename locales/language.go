package locales

import "github.com/egoist/mygo/i18n"

// CatalogLanguage returns the supported catalog language for this locale.
// Use it to select text that had to be sanitized in advance. Ordinary messages
// should keep the original locale for formatting and pseudo-localization.
func (m Messages) CatalogLanguage() string {
	if i18n.IsPseudo(m.locale) {
		return Catalog.Source()
	}
	if lang := i18n.Match([]string{m.locale}, Catalog.Languages()); lang != "" {
		return lang
	}
	return Catalog.Source()
}
