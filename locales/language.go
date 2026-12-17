package locales

import "github.com/egoist/mygo/i18n"

// CatalogLanguage 将区域变体与未知语言映射到实际支持的目录语言。
// 只用于选择必须预先脱敏的文本；普通消息仍按原始 locale 排版和格式化。
func (m Messages) CatalogLanguage() string {
	if i18n.IsPseudo(m.locale) {
		return Catalog.Source()
	}
	if lang := i18n.Match([]string{m.locale}, Catalog.Languages()); lang != "" {
		return lang
	}
	return Catalog.Source()
}
