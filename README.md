# Vholta para iPhone y iPad

Comunidades, llamadas, mensajes y archivos que viajan directamente de un dispositivo a otro. No hay ningún servidor: ni
en la nube ni en tu casa. Esta es la app para iOS; habla con las versiones 3 de Windows y Android.

**No ha pasado una auditoría.** [docs/SECURITY.md](docs/SECURITY.md) dice qué protege y, sobre todo, qué no.

## Instalarla

Necesitas iOS 17 o posterior. La app no está en la App Store y el archivo `.ipa` va **sin firmar**, porque firmarlo exige
una cuenta de Apple. Se instala con una herramienta que lo firma con la tuya:

1. Descarga `Vholta-….ipa` desde la última compilación correcta, en la pestaña **Actions** → artefacto `Vholta-ipa`.
2. Ábrelo con [AltStore](https://altstore.io), [SideStore](https://sidestore.io) o [Sideloadly](https://sideloadly.io).
3. En el iPhone activa **Ajustes → Privacidad y seguridad → Modo de desarrollador**.

Con una cuenta gratuita de Apple la firma dura 7 días y hay que renovarla; con una de pago, un año. Tu cuenta de Vholta y
tus mensajes se quedan al renovar.

## Qué cambia respecto a Android y Windows

| | |
| --- | --- |
| En segundo plano | iOS detiene la app unos segundos después de salir. Sin servidor, nadie puede despertarla: los mensajes esperan a que la abras. Las llamadas siguen con la pantalla apagada |
| Bluetooth | Habla con otros iPhone y con Android 10 o posterior. No con Windows, que usa el Bluetooth clásico, al que iOS no deja llegar |
| Red local | iOS no deja anunciarse a toda la red, así que Vholta recorre sus direcciones una por una cada 40 segundos |
| Tor | Va dentro de la app. Puentes: Snowflake y WebTunnel |
| Compartir pantalla | Se ve la de los demás, pero no se puede compartir la del iPhone |
| Bots y versiones nuevas | Los bots se ejecutan en un ordenador. Las versiones se instalan como la primera vez |

## Compilarla

GitHub Actions la compila y la prueba en cada cambio: [.github/workflows/ios.yml](.github/workflows/ios.yml). En un Mac con
Xcode 27, Go 1.27 y Node:

```sh
sh ios/build.sh                      # el motor en Go, Tor y la interfaz
open ios/Vholta.xcodeproj            # elige tu equipo de firma y compila
```

## Dónde está cada cosa

```
ios/Vholta/            la app en Swift: vista web, Bluetooth, llavero, avisos, archivos
ios/test/              la usa en un iPhone simulado, con un ordenador al otro lado
ui/                    la interfaz, la misma en todos los sistemas (Preact)
*.go, internal/        el motor: cifrado, enlaces, comunidades, llamadas
internal/tor/inside.go Tor dentro de la propia app, porque iOS no deja lanzar otros programas
docs/                  el protocolo y la seguridad
```

`ios/build.sh` reúne en `Licences.txt` las licencias de todo lo que va dentro, y la app lo lleva consigo.
