# NAS

La sección NAS gestiona los usuarios de **Samba** (compartición de archivos en red local) sin tocar la terminal.

Corre en un contenedor con la imagen mantenida `ghcr.io/servercontainers/samba`, por el puerto 445 (SMB2/SMB3). Lo borrado desde la red va a la papelera oculta `.deleted` de la carpeta.

!!! note "Nombres y claves"
    Nombres: minúsculas, números y `_`, empezando con letra. Claves: letras, números y `. _ @ # % + = , ! ? * : / -`, sin espacios. Si no ponés clave se genera una.

## Acciones

| Acción | Descripción |
|---|---|
| Agregar usuario | Crea el usuario del sistema y lo registra en Samba |
| Cambiar clave | Actualiza la contraseña de Samba del usuario |
| Eliminar usuario | Borra el usuario de Samba (no elimina el usuario del sistema) |

Cada acción recarga la configuración de Samba automáticamente al guardar.

## Conectar desde otro equipo

=== "Windows"
    Abrí el Explorador de archivos → barra de dirección → `\\<IP-del-server>`

=== "macOS"
    Finder → Ir → Conectarse al servidor → `smb://<IP-del-server>`

=== "Linux"
    ```bash
    # Montar temporalmente
    sudo mount -t cifs //<IP>/warden /mnt/warden -o user=<usuario>
    ```

!!! tip "IP fija"
    Para que la dirección no cambie, asigná una IP estática al server desde tu router (reserva DHCP por MAC).

## Acceso por VPN

Si tenés Tailscale configurado, podés acceder al NAS desde cualquier lugar usando la IP Tailscale del server (`100.x.x.x`).

```bash
# CLI — ver usuarios actuales (con -v, también las claves)
sudo warden nas users
```

## Actualizar desde la imagen anterior (dperson/samba)

Las instalaciones hechas antes de este cambio usaban `dperson/samba`, abandonada desde 2020. Para pasar a la nueva basta con reinstalar el NAS (Catálogo → NAS) o correr `sudo warden nas reload`: se regenera la configuración con los mismos usuarios y claves. Los archivos no se tocan: siguen siendo del grupo `smb` (101), que la imagen nueva usa para escribir.
