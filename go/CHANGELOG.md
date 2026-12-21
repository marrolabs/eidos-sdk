# Cambios

Formato basado en [Keep a Changelog](https://keepachangelog.com/es-ES/1.1.0/) y [SemVer](https://semver.org/lang/es/). Mientras la versión mayor sea 0, una versión menor puede romper la API pública y este archivo lo dice.

## 0.1.0 - 2026-12-21

Primera versión del SDK de Go para la API `/v1` de Eidos.

Generado desde el contrato del 2026-12-20 (SHA-256 `f7e3836b259a1f68dde2b6f2a2dc6f4cdfa2f2215750043052650b92588e503e`).

- Las 57 operaciones de `/v1` en servicios tipados (`Invoices`, `Receipts`, `Issuers`, `Events`, `WebhookEndpoints`, ...) y `Client.Do` para lo que aún no tenga servicio.
- Emisión con `IdempotencyKey` (propia o generada, la misma en cada reintento) y `Wait` (`Prefer: wait=N`).
- Reintentos con espera exponencial y `Retry-After`; un `POST` sin clave nunca se repite tras un error de red.
- Modelos generados con nombres de Go: iniciales en mayúsculas (`IssuerID`, `UploadURL`, `RUC`, `SRIAuthorizationLookup`) y cada constante de enumeración con el prefijo de su tipo (`LicenseTierTrial`, `WaitBodyReasonQueued`, `CertificateChangedDataChangeRemoved`).
- Errores tipados (`Error`, `ConnectionError`, `DecodeError`) con `errors.Is` por código.
- Decimales con su texto exacto (`eidos.Decimal`); jamás `float64`.
- Paginación (`All`) y sincronización por eventos (`Events.Last`, `Events.Iterate`).
- Subida de la firma electrónica por el enlace de un solo uso (`Issuers.UploadCertificate`).
- Verificación de webhooks (`webhooks.Verify`) con los vectores compartidos.
- Transporte estricto: sin redirecciones, `https` salvo bucle local, topes de lectura; el SDK no registra nada ni lee variables de entorno para su configuración (el transporte por omisión respeta las de proxy, como `net/http`).
