# Cambios

Formato basado en [Keep a Changelog](https://keepachangelog.com/es-ES/1.1.0/) y [SemVer](https://semver.org/lang/es/). Desde la 1.0.0 una versión menor no rompe la API pública; qué se promete y qué no, en [Compatibilidad](../README.md#compatibilidad).

## 1.2.0 - 2027-01-01

- Método nuevo `Receipts.Cancel(ctx, id)`: cancela un comprobante que Eidos todavía no está enviando al SRI. Devuelve el comprobante, `rejected` y con `CancelledAt`. Si ya no se puede cancelar, da `ErrInvalidState` y el miembro `reason` del error dice por qué. Repetirlo es inocuo, así que se reintenta como una lectura (errores de red, `502` y `504`).
- Campo nuevo `Receipt.CancelledAt` y constante `EventTypeReceiptCancelled` (`"receipt.cancelled"`), que `AsReceiptStatusEvent` decodifica como los demás eventos de estado.
- Campos nuevos `SMTPSettings.PausedAt` y `SMTPSettings.PausedReason`: la pausa del correo cuando el servidor rechaza las credenciales. Código de error nuevo `CodeSMTPCredentialsRejected` con su centinela `ErrSMTPCredentialsRejected`.
- `CreateWebhookRequest.Events` admite un tipo más (15), por el evento nuevo.
- Una cancelación emite `receipt.cancelled` y **no** `receipt.rejected`: quien espere el rechazo por webhook no se entera de ella si no agrega el evento nuevo.
- Las versiones anteriores siguen funcionando con el servicio: reciben los campos nuevos sin error y los ignoran. Lo único que notan es el evento nuevo: en ellas `AsReceiptStatusEvent` devuelve `ErrInvalidArgument` para un `receipt.cancelled` (se lee con `DecodeData`).
- Generado desde el contrato del 2027-01-01 (SHA-256 `34d6be8b0f0f4568bd6a18943a6ae500b069ccec9c838253f8c934743919682f`).

## 1.1.0 - 2026-12-22

- Constante nueva `LicenseTierEntrepreneur` (`"entrepreneur"`): la licencia Emprendedor de Eidos (1 RUC, 1.000 comprobantes al año). Las versiones anteriores ya reciben ese valor sin error, como texto en `LicenseTier`.
- Generado desde el contrato del 2026-12-22 (SHA-256 `e6d1a84d00c74adab0d798afd165b3b1854c1aae8c9d03981e2525183622cd47`).

## 1.0.2 - 2026-12-22

- Un corte de red mientras se lee el cuerpo de una respuesta exitosa (2xx) se reintenta en las lecturas, las descargas y las emisiones (con la misma clave y los mismos bytes), como cualquier error de red; las demás llamadas siguen devolviendo `*ConnectionError` sin repetir.
- `scripts/apicheck` solo cuenta los cambios de la capa generada que la API pública alcanza (alias, tipos de campos y de firmas, de forma transitiva), calculado sobre la versión publicada. Sin cambios en la API ni en el comportamiento.
- Pruebas nuevas: todo parámetro de ruta del contrato se valida antes de enviar, y la subida de la firma no deja el enlace completo en ningún error.
- README: nota sobre las dependencias de prueba que figuran en `go.mod`.
- El contrato recupera las descripciones de las propiedades que usan enumeraciones compartidas; solo cambian comentarios del código generado.
- Generado desde el contrato del 2026-12-22 (SHA-256 `f36070ebb3536a879c150ad365f3fcd7b747e0bd4eb0421e82d8f30b2254c728`).

## 1.0.1 - 2026-12-22

- Las pruebas del módulo ya no leen archivos fuera de él: `go test` pasa también desde el módulo descargado. Sin cambios en la API ni en el comportamiento.
- Generado desde el contrato del 2026-12-22 (SHA-256 `383a1a40b4df9c5f3cef707b3cff62425dd775a3ef69be8979e8164b70593c72`), el mismo de la 1.0.0.

## 1.0.0 - 2026-12-22

Primera versión estable, tras una auditoría del SDK. Desde aquí la API pública sigue SemVer: los parches no la cambian, las versiones menores solo agregan y un cambio incompatible exige una ruta mayor nueva (`.../go/v2`); `scripts/apicheck` lo vigila contra la última 1.x publicada con `apidiff`, incluidos los campos de los tipos generados que la fachada reexporta con alias. Lo que queda fuera de la promesa (valores nuevos de enumeraciones y códigos de error, literales sin nombres de campo, textos de error, versión mínima de Go, detalles de reintentos) está en [Compatibilidad](../README.md#compatibilidad). Los cambios que siguen son respecto de `0.1.0`.

Generado desde el contrato del 2026-12-22 (SHA-256 `383a1a40b4df9c5f3cef707b3cff62425dd775a3ef69be8979e8164b70593c72`).

- Los ids de ruta se validan antes de enviar (vacío, `.`, `..`, `/`, `?`, `#`, `%`, espacios o caracteres de control, también los de Unicode dan `ErrInvalidArgument` sin enviar nada).
- `Client.Do` solo acepta `IdempotencyKey` en las rutas de emisión; en otras da `ErrInvalidArgument`.
- Los topes publicados se validan en local: `Limit` de 1 a 100 en toda lista y logo de hasta 200 000 bytes.
- Un `DELETE` repetido tras un intento ambiguo (error de red, tiempo agotado del intento, `502` o `504`) que recibe `404` se da por hecho.
- Los errores de `Issuers.UploadCertificate` ya no se desenvuelven a tipos de red concretos (`errors.As` a `*net.OpError` no los encuentra); `errors.Is` sigue funcionando con los centinelas estándar. Todos pasan por el limpiador del enlace; también las claves y el `code` que contengan el enlace.
- `Error()` limpia caracteres de control y de formato y corta el texto a 200 caracteres (siempre termina en `…` si se cortó); los miembros del `Problem` se leen uno a uno y un BOM inicial se ignora.
- `WithRetryPolicy` se valida en `NewClient` y se completa; la espera y la fluctuación no se desbordan; `Retry-After` solo acepta dígitos o una fecha HTTP, y un `retry_after` del cuerpo que no sea un número entero de segundos cuenta como por encima del tope.
- Si el plazo del contexto vence antes de la espera de un reintento, se devuelve de inmediato el último `*Error`.
- La paginación detecta un cursor repetido entre los últimos 1024 (un ciclo más largo no se detecta; la memoria queda acotada) y `Events.Iterate` exige que la secuencia avance; `Client.Do` con `204` o cuerpo vacío devuelve `nil` sin tocar `out`.
- `SMTPSettings.LastTest` ahora es un puntero: `nil` significa que nunca se probó (el contrato lo publica como `null`). Cambio de la API pública.
- `eidos.Ptr(v)` crea punteros a valores para los campos opcionales; `webhooks.SignatureHeader` es el nombre de la cabecera de firma (`Eidos-Signature`).
- Siglas en mayúsculas en todos los nombres exportados, también las del SRI: `VATCode`, `Totals.VAT`, `Totals.ICE`, `Totals.IRBPNR`, `ReceiptLinks.RIDE`, `Issuer.RIMPE`, `IssuerRIMPE…`, `…TaxICE`, `…TaxIRBPNR` y `SMTPAuthOAuth2`. Cambio de la API pública.
- Las listas y mapas opcionales son valores y no punteros, en los cuerpos de las peticiones (`Metadata map[string]string`, `AdditionalFields []AdditionalFieldInput`, `CreditNoteReissueRequest.Items`, …) y también en las respuestas (`Problem.Errors`, `ReceiptEvent.Detail`, `ReissuePlan.AdditionalFields`); `nil` y vacío se omiten del JSON, que Eidos lee igual que «ausente». Cambio de la API pública.
- `Decimal` ya no se compara con `==` (no compila; compararía textos): se agregan `Equal`, `Cmp` e `IsZero`, que comparan números; `Decimal()` pasa a llamarse `Shopspring()` y se quita el alias `Money`. Cambio de la API pública.
- `eidos.Date` es un tipo propio del SDK (antes, el de `oapi-codegen/runtime`): JSON exacto `"AAAA-MM-DD"` con fecha de calendario válida, `ParseDate`, `NewDate`, `DateOf`, `Time()` (medianoche UTC), `String()`, `IsZero()`, `Before`/`After` y comparable con `==`; `ErrDateSyntax`. `DateOf(t)` devuelve `(Date, error)`: la hora cero (`time.Time{}`) y los años fuera de 1..9999 son un error, como en `NewDate`. Cambio de la API pública.
- Un solo `Mode` y un solo `Environment` en toda la API, tomados de los esquemas compartidos del contrato: `eidos.Mode` (`ModeTest`, `ModeLive`) es el de las claves (`ModeOf`), de `Event.Mode` y de cada recurso con modo (`Receipt`, `ReceiptPreview`, `SMTPSettings`, `EmailTemplate`, `WebhookEndpoint`, los eventos), y `eidos.Environment` (`EnvironmentPruebas`, `EnvironmentProduccion`) el de `Receipt`, `ReceiptPreview`, `ServiceStatus` y `Usage`, así que `smtp.Mode == r.Mode` compila sin conversiones. Se quitan las copias por esquema (`ReceiptMode`, `SMTPSettingsMode`, `WebhookEndpointMode`, `ReceiptEnvironment`, `ServiceStatusEnvironment`, `UsageEnvironment`, `EmailTemplateMode`, `ReceiptPreviewMode`, `ReceiptPreviewEnvironment`, `WebhookEndpointCreatedMode`, los `…EventMode` y sus constantes). Cambio de la API pública.
- `eidos.ReceiptType` (`ReceiptTypeInvoice`, `ReceiptTypeCreditNote`, …) y `eidos.ReceiptStatus` (`ReceiptStatusPending`, `ReceiptStatusSent`, `ReceiptStatusAuthorized`, `ReceiptStatusRejected`) son los tipos de `Receipt.Type`, `Receipt.Status`, `ReceiptPreview.Type` y `UsageRow.Type`; se quitan `UsageRowType` y sus constantes. Cambio de la API pública.
- Filtros de comprobantes tipados: `ReceiptListParams.Type` es `ReceiptType`, `Status` es `ReceiptStatus` y `CreatedFrom`/`CreatedTo` son `Date` (la fecha cero queda sin fijar), en vez de texto que se validaba al llamar. Cambio de la API pública.
- Constantes `EventType<Nombre>` (texto sin tipo) por cada webhook del contrato, para comparar con `Event.Type` (`eidos.EventTypeReceiptAuthorized`). Dejan de exportarse los tipos generados que la fachada reemplaza: `EventObject` (con `EventObjectMode*`, `EventObjectType*` y sus métodos de unión), `EventList`, `ReceiptList`, `IssuerList`, `WebhookDeliveryList` y `LogoRequest`. Cambio de la API pública.
- Las fechas de las peticiones son `Date` (`ModifiedDocumentInput.Date`, `ReimbursementInput.Date`, `SupportInput.Date`, `SupportDocumentInput.Date`, `GuideSupportInput.Date`, `TransportStart` y `TransportEnd` de las guías, antes texto): una fecha obligatoria en cero falla en local, antes de enviar, con un error que envuelve `ErrInvalidArgument` y `ErrDateSyntax`. Cambio de la API pública.
- Siete enumeraciones compartidas, un solo tipo cada una: `SMTPAuth` (`SMTPAuthPassword`, `SMTPAuthOAuth2`), `OtherTaxKind`, `SupportTaxKind`, `IdentificationType` (`IdentificationTypeRUC`, `IdentificationTypeCedula`, …), `SupplierIdentificationType`, `SettingsScope` (`SettingsScopeAccount`, `SettingsScopeIssuer`) y `SRIServiceState`. Se quitan las copias por esquema y sus constantes: `BuyerInputIDType`, `IdentificationRequestIDType`, `SupplierInputIDType`, `SettlementSupplierInputIDType`, `SMTPSettingsAuth`, `SMTPSettingsRequestAuth`, `SMTPSettingsScope`, `EmailTemplateScope`, `ItemOtherTaxInputTax`, `OtherTaxTotalTax`, `SRIServiceStatesAuthorization` y `SRIServiceStatesReception`. Cambio de la API pública.
- `Idempotency-Key` pasó a ser opcional en el contrato de las seis emisiones (con `dry_run`); el SDK sigue enviando siempre una clave en las emisiones y nunca en `Preview`.
- El token de subida publica su patrón en el contrato y el SDK lo comprueba con la misma expresión.
- El generador de modelos rechaza nombres de esquema o de webhook que no sean identificadores simples y neutraliza los textos del contrato que van en comentarios; `scripts/sync-openapi` rechaza ese contrato antes de fijarlo.
- README: correcciones sobre reintentos y `DecodeError`, aviso sobre el enlace de subida en las trazas y nota sobre uso intenso y límites de Eidos.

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
