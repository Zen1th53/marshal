package language

import (
	"strings"
	"testing"
)

// A language is named only when it is sure; a wrong name would be worse than none.
func TestOf(t *testing.T) {
	for words, want := range map[string]string{
		"One task only: add method Count() int to Store in store/store.go, with a test, and change nothing else.": "English",
		"Add method Names() []string to Store, sorted by name, with a test. Run go test ./... before you end.":    "English",
		"Don't change the menu. The button “Сохранить” should say what it does.":                                  "English",
		"Добавь метод Count в store/store.go и напиши тест, чтобы всё было проверено.":                            "Russian",
		"Store에 Count 메서드를 추가하고 테스트도 작성해 주세요.":                                                                    "Korean",
		"StoreにCountメソッドを追加して、テストも書いてください。":                                                                       "Japanese",
		"给商店添加一个计数方法，并写测试。":                                                                                       "Chinese",
		"Greet": "",
		"Store ga Count metodini qo'sh va test yoz.":                             "",
		"The index is out of range with this list. Shu xatoni tuzat iltimos.":    "",
		"“Add the button with that text” degan tugmani yasab ber.":               "",
		"Füge die Methode Count hinzu, mit einem Test.":                          "",
		"Ergaenze die Methode Count und schreibe einen Test.":                    "",
		"Store га Count методини қўш ва тест ёз.":                                "",
		"Додай метод Count і напиши тест, щоб усе було перевірено.":              "",
		"Додай тест, щоб не було помилок.":                                       "",
		"Добави метод и напиши тест, който ще проверява всичко.":                 "",
		"Дадай тэст, каб не было памылак.":                                       "",
		"أضف الطريقة Count إلى المتجر مع اختبار":                                 "",
		"Translate this into better words, and keep the length: 저장하고 닫기를 눌러 주세요": "",
		"": "",
	} {
		l := Of(words)
		if l.Name != want {
			t.Errorf("%q is %q, not %q", words, l.Name, want)
		}
		for _, text := range []string{l.Ask(), l.Remind()} {
			if want != "" && !strings.Contains(text, want) || want == "" && (l.First == "") == strings.Contains(text, "“") {
				t.Errorf("%q: %s", words, text)
			}
		}
	}
	if l := Of("Fix store/store.go v1.2 now. Then rest.\nMore"); l.First != "Fix store/store.go v1.2 now." {
		t.Errorf("first %q", l.First)
	}
}
