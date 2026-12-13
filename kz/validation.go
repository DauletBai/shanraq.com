package kz

import "net/http"

var validationText = map[string]map[string]string{
	"en": {
		"required":       "This field is required.",
		"invalid_text":   "Enter valid text without null characters.",
		"invalid_email":  "Enter a valid email address.",
		"too_short":      "This text is too short.",
		"too_long":       "This text is too long.",
		"too_small":      "This value is too small.",
		"too_large":      "This value is too large.",
		"invalid_choice": "Select one of the available options.",
		"":               "Check this value.",
	},
	"kk": {
		"required":       "Бұл өрісті толтырыңыз.",
		"invalid_text":   "Нөлдік таңбасы жоқ жарамды мәтін енгізіңіз.",
		"invalid_email":  "Дұрыс электрондық пошта мекенжайын енгізіңіз.",
		"too_short":      "Мәтін тым қысқа.",
		"too_long":       "Мәтін тым ұзын.",
		"too_small":      "Мән тым кіші.",
		"too_large":      "Мән тым үлкен.",
		"invalid_choice": "Ұсынылған нұсқалардың бірін таңдаңыз.",
		"":               "Енгізілген мәнді тексеріңіз.",
	},
	"ru": {
		"required":       "Заполните это поле.",
		"invalid_text":   "Введите корректный текст без нулевых символов.",
		"invalid_email":  "Укажите корректный адрес электронной почты.",
		"too_short":      "Текст слишком короткий.",
		"too_long":       "Текст слишком длинный.",
		"too_small":      "Значение слишком маленькое.",
		"too_large":      "Значение слишком большое.",
		"invalid_choice": "Выберите один из доступных вариантов.",
		"":               "Проверьте введённое значение.",
	},
}

// ValidationMessages translates field codes for HTML forms or use with
// shanraq.WithValidationMessages. Unknown codes receive a generic message.
func ValidationMessages(r *http.Request, fields map[string]string) (string, map[string]string) {
	lang := Language(r)
	text := validationText[lang]
	messages := make(map[string]string, len(fields))
	for field, code := range fields {
		msg := text[code]
		if msg == "" {
			msg = text[""]
		}
		messages[field] = msg
	}
	return lang, messages
}
