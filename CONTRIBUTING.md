# Contribuindo

Obrigado pelo interesse! O CelularMic é pequeno de propósito:
Go puro no PC (sem cgo) e Java puro no Android (sem AndroidX/Gradle).
Contribuições que mantenham essa simplicidade são as mais bem-vindas.

## Ambiente

- **PC:** Go 1.23+. Testes: `cd pc && go test ./...`
  (o CI também roda `go vet` para Linux e Windows).
- **Android:** JDK 17 + Android SDK (`platforms;android-34`,
  `build-tools;34.0.0`). Build: `./android/build-apk.sh`.
  O ícone é gerado por `android/make-icon.py` (Pillow).

## Antes de abrir PR

1. Rode os testes do PC e compile os dois lados.
2. Mudou o protocolo? Atualize `docs/PROTOCOLO.md` no mesmo PR.
3. Nada de segredo, binário compilado ou chave no repositório
   (o `.gitignore` já cobre os casos comuns).
4. Commits pequenos e descritivos, em português ou inglês.

## Ideias bem-vindas

Veja o Roadmap no README. Para algo maior (ex.: cliente iOS, Opus),
abra uma issue antes para alinharmos o desenho.
