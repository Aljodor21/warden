# CLI — comando `warden`

```bash
warden          # abre el menú interactivo principal
warden <cmd>    # ejecutar un subcomando directamente
```

## Referencia completa

| Subcomando | Qué hace | Equivalente en panel |
|---|---|---|
| `status` | Discos, disco de backup, catálogo | Dashboard / Backups |
| `doctor` | Chequeo de salud: firewall, docker, discos, backup | — |
| `install` | Lanza el instalador (`bootstrap.sh`) | — |
| `panel` | Instala/recompila/activa `warden-panel` | — |
| `backup` | Respalda todo el catálogo (restic) | Backups → Hacer backup ahora |
| `verify` | `restic unlock` de candados viejos y luego `restic check`. Si falla por un candado no lo reporta como daño; `watch` avisa si pasan más de 3 días sin un check OK | Backups → Backup automático |
| `register` | Fija el disco en `/etc/fstab` y activa los timers | Backups → Activar |
| `restore` | Restaura desde un disco de backup | Backups → Restaurar |
| `import <fuente> [tag]` | Importa un compose externo al formato warden | Tienda → Pegar compose |
| `install-component <tag>` | Instala un componente del catálogo | Tienda / Catálogo → Instalar |
| `publish` | Regenera el ingress de Cloudflare desde el catálogo | Automático al guardar app |
| `runner <url> <token>` | Registra un self-hosted runner de GitHub Actions | Catálogo → Registrar runner |
| `vpn` | Instala y conecta Tailscale | Sistema → VPN |
| `vpn exit-node on\|off` | Activa/desactiva este server como salida de internet | — |
| `vpn subnet on [CIDR]\|off` | Anuncia una subred por Tailscale | — |
| `cloudflare-init` | Crea el túnel de Cloudflare (primera vez) | Sistema → Cloudflare |
| `cloudflare-reset` | Borra el túnel y la sesión para reconfigurar | Sistema → Cloudflare |
| `secrets init` | Genera la llave age de cifrado | Sistema → Secretos |
| `secrets save` | Cifra y guarda credenciales del túnel | Sistema → Secretos |
| `secrets restore` | Restaura credenciales cifradas | Sistema → Secretos |
| `ntfy` | Instala y configura el servidor de alertas push | Sistema → ntfy |
| `motd` | Instala el saludo al iniciar sesión SSH | — |
| `reset` | Borra TODO lo que warden instaló/configuró | Sistema → Zona de peligro |
| `catalog` | Lista los componentes del catálogo | Catálogo |
| `menu` | Abre el menú principal (es lo que hace `warden` sin argumentos) | — |
| `list-disks` | Lista los discos físicos del equipo | — |
| `disk` | Menú de gestión de discos: montar, desmontar, preparar | Backups |
| `init-disk <dev>` | Prepara un disco NUEVO como destino de backup | Backups → Preparar disco |
| `backup-toggle <tag> on\|off` | Incluye o excluye un componente del backup automático | Backups |
| `nas <accion> ...` | Usuarios del NAS: `adduser`, `passwd`, `deluser`, `users` | NAS |
| `watch` | Revisa los contenedores del catálogo y avisa por ntfy si alguno cayó o si la red del servidor dejó de coincidir con `WARDEN_LAN` o con la ruta del Subnet Router de Tailscale, o si esa ruta está sin aprobar en Tailscale. Solo avisa, no cambia nada | — |
| `watch install` | Activa el timer de `watch` (cada 5 min) | Sistema → Activar avisos |
| `firewall [--lan <red>]` | Vuelve a aplicar las reglas de LAN de ufw (panel, SSH, Samba). Con `--lan` guarda esa red en `site.conf` primero. Solo acepta redes privadas y borra únicamente las reglas que puso warden | Sistema → Aplicar red |
| `lan` | Muestra en JSON la red configurada (`WARDEN_LAN`) y la detectada | Sistema → Red de la casa |
| `horario` | Estado del apagado/encendido automático (JSON) | Sistema → Apagado y encendido automático |
| `horario on <apagar> <prender>` | Apaga cada día a la hora `apagar` (HH:MM), esperando a que termine un backup en curso, y deja programado con `rtcwake` el encendido a la hora `prender`. Si no puede programar el encendido, no apaga. Requiere en el BIOS Deep Sleep Control y Auto On Time desactivados | Sistema → Activar |
| `horario off` | Desactiva el horario y borra la alarma del RTC | Sistema → Desactivar |
| `updates` | Revisa qué apps instaladas tienen versión nueva comparando el digest de su imagen con el del registro (no descarga nada). Guarda el resultado en `/var/lib/warden/updates.json` y avisa por ntfy de las nuevas. Si la consulta de una app falla (Docker Hub limita sin cuenta) conserva el último estado y la marca como "no se pudo revisar". `watch` lo corre solo una vez al día | Catálogo → Revisar ahora |
| `update <tag>` | Baja la imagen nueva (si el registro la bloquea, no toca la app y lo avisa), hace backup, recrea la app sin volver a descargar, espera a que arranque (hasta 5 min) y comprueba que cada contenedor corra la imagen recién bajada. Si el backup falla no actualiza. Las apps de CI/CD se actualizan con push a su repo | Catálogo → Actualizar |
| `notify-url <url>` | Guarda la URL del servidor ntfy para las alertas push | Sistema → ntfy |
| `homepage` | Regenera la configuración de Homepage y la recarga | — |

## Variables de entorno

| Variable | Efecto |
|---|---|
| `WARDEN_DRY_RUN=1` | Modo simulación — muestra qué haría sin ejecutar nada |

## Menú interactivo

`warden` sin argumentos abre un TUI con `gum` donde podés navegar todas las opciones con flechas y Enter. Útil para explorar sin recordar los subcomandos.

## Estructura del binario

```
bin/warden          Script principal — menú + despacho de subcomandos
lib/                Núcleo: distro, UI (gum), catálogo, presets, helpers
modules/            Una pieza por función: docker, backup, cloudflare, vpn…
```
