# Tienda

![Tienda](../screenshots/screenshot-tienda.png)

La Tienda muestra más de 100 apps self-hosted listas para instalar, tomadas de las [plantillas de la comunidad de Portainer](https://github.com/portainer/portainer/blob/develop/api/stacks/templates.json).

## Instalar una app

1. Buscá la app por nombre o categoría.
2. Hacé click en **Instalar**.
3. El log de instalación aparece fijo en pantalla — podés seguir navegando.

warden detecta si la app tiene una **receta curada** (en `stacks/`) y la usa directamente. Si no, importa el Compose de Portainer y lo adapta al formato warden automáticamente.

Las apps ya instaladas aparecen marcadas visualmente y no se pueden instalar dos veces.

## Apps con receta curada

Estas apps tienen `docker-compose.yml` y configuración optimizada en `stacks/`:

| App | Stack incluido |
|---|---|
| Vaultwarden | Gestor de contraseñas compatible con Bitwarden |
| Immich | Galería de fotos self-hosted |
| Docmost | Wiki colaborativa |
| Excalidraw | Pizarra colaborativa |
| ntfy | Servidor de alertas push |
| UpSnap | Prender (Wake-on-LAN), apagar y ver el estado de otros equipos de la casa. Puerto 8090, solo casa y Tailscale |

### UpSnap: prender y apagar un PC con Windows

1. En el PC: activar Wake on LAN en el BIOS y en la tarjeta de red, apagar el Inicio rápido (`powercfg /h off`) y, si UpSnap tiene que ver si está prendido, permitir el ping desde la red de la casa.
2. Al instalar UpSnap, warden genera la llave `/etc/warden/upsnap/ssh/id_ed25519` y muestra la línea para pegar en `C:\ProgramData\ssh\administrators_authorized_keys` (con OpenSSH Server activo). La línea lleva `command="shutdown /s /t 0"`: con esa llave solo se puede apagar el PC.
3. En UpSnap, en el equipo, el comando de apagado es `ssh -i /keys/id_ed25519 -o StrictHostKeyChecking=accept-new -o UserKnownHostsFile=/app/pb_data/known_hosts <usuario>@<ip>`.

Creá el usuario admin de UpSnap apenas lo instales: el primero que entra lo crea.

## Instalar desde un Compose propio

Al final de la tienda hay un campo para pegar un `docker-compose.yml` propio o una URL que lo contenga. warden lo importa, extrae el nombre del contenedor, los volúmenes y los puertos, y lo registra en el catálogo.

```bash
# Equivalente en CLI
warden import /ruta/al/docker-compose.yml miapp
```

!!! warning "Modo admin requerido"
    Para instalar apps necesitás desbloquear el modo admin con el candado de arriba a la derecha.
