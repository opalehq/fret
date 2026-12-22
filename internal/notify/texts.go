package notify

import (
	"strconv"
	"strings"
)

// The messages are written here, not in the interface: nobody has it open when they leave. Their
// language is a setting. Counted texts list their plural forms: one|other, or one|few|many.
type wordings struct {
	shipment    string // name of an unnamed shipment
	delivered   string
	failed      string
	notUnpacked string
	duplicates  string
	test        string
}

var texts = map[string]wordings{
	"en": {"Shipment of {n} parcel|Shipment of {n} parcels", "{n} delivered", "{n} failed", "{n} not unpacked", "{n} already in the warehouse",
		"Test received: Fret will write here when a shipment is over."},
	"fr": {"Envoi de {n} colis", "{n} livré|{n} livrés", "{n} en échec", "{n} non déballé|{n} non déballés", "{n} déjà en entrepôt",
		"Test reçu : Fret écrira ici quand un envoi est terminé."},
	"de": {"Sendung mit {n} Paket|Sendung mit {n} Paketen", "{n} zugestellt", "{n} fehlgeschlagen", "{n} nicht ausgepackt", "{n} bereits im Lager",
		"Test angekommen: Fret schreibt hier, wenn eine Sendung abgeschlossen ist."},
	"es": {"Envío de {n} paquete|Envío de {n} paquetes", "{n} entregado|{n} entregados", "{n} con error", "{n} sin desempacar", "{n} ya en el almacén",
		"Prueba recibida: Fret escribirá aquí cuando termine un envío."},
	"it": {"Spedizione di {n} pacco|Spedizione di {n} pacchi", "{n} consegnato|{n} consegnati", "{n} con errore|{n} con errori", "{n} non spacchettato|{n} non spacchettati", "{n} già in magazzino",
		"Prova ricevuta: Fret scriverà qui quando una spedizione è conclusa."},
	"pl": {"Przesyłka z {n} paczką|Przesyłka z {n} paczkami|Przesyłka z {n} paczkami", "doręczone: {n}", "nieudane: {n}", "nierozpakowane: {n}", "już w magazynie: {n}",
		"Test odebrany: Fret napisze tutaj, gdy przesyłka się zakończy."},
	"pt": {"Envio de {n} encomenda|Envio de {n} encomendas", "{n} entregue|{n} entregues", "{n} com erro", "{n} por desembalar", "{n} já no armazém",
		"Teste recebido: o Fret escreve aqui quando um envio terminar."},
	"ru": {"Отправление из {n} посылки|Отправление из {n} посылок|Отправление из {n} посылок", "доставлено: {n}", "с ошибкой: {n}", "не распаковано: {n}", "уже на складе: {n}",
		"Тест получен: Fret напишет сюда, когда отправление завершится."},
}

// plural fills a counted text.
func plural(lang, text string, n int) string {
	forms := strings.Split(text, "|")
	i := 1
	switch lang {
	case "fr", "pt":
		if n < 2 {
			i = 0
		}
	case "pl", "ru":
		few := n%10 >= 2 && n%10 <= 4 && (n%100 < 12 || n%100 > 14)
		switch {
		case n == 1 || lang == "ru" && n%10 == 1 && n%100 != 11:
			i = 0
		case !few:
			i = 2
		}
	default:
		if n == 1 {
			i = 0
		}
	}
	return strings.ReplaceAll(forms[min(i, len(forms)-1)], "{n}", strconv.Itoa(n))
}

// wording is the title and the text of a message: "48 delivered, 2 failed".
func wording(lang string, r Report) (title, message string) {
	w := texts[lang]
	title = r.Name
	if title == "" {
		title = plural(lang, w.shipment, r.Parcels)
	}
	var parts []string
	for _, c := range []struct {
		n    int
		text string
	}{{r.Delivered, w.delivered}, {r.Failed, w.failed}, {r.NotUnpacked, w.notUnpacked}, {r.Duplicates, w.duplicates}} {
		if c.n > 0 {
			parts = append(parts, plural(lang, c.text, c.n))
		}
	}
	return title, strings.Join(parts, ", ")
}
