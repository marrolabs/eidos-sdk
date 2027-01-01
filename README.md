# SDK de Eidos

Clientes para la API de facturación electrónica de [Eidos](https://docs.eidos.marrolabs.com) (`/v1`), el servicio de Marro Labs para emitir comprobantes electrónicos del SRI (Ecuador): facturas, notas de crédito y débito, retenciones, guías de remisión y liquidaciones de compra.

**Estado: estable (1.x).** La API pública sigue [SemVer](https://semver.org/lang/es/): qué se promete y qué no, en [Compatibilidad](#compatibilidad); los cambios, en el [`CHANGELOG`](go/CHANGELOG.md).

- Go: `github.com/marrolabs/eidos-sdk/go` (esta guía).
- Contrato: [`openapi/v1.json`](openapi/v1.json), copia fijada de <https://api.eidos.marrolabs.com/v1/openapi.json>.
- Documentación de la API: <https://docs.eidos.marrolabs.com>.

## Instalación (Go)

```sh
go get github.com/marrolabs/eidos-sdk/go
```

Requiere Go 1.26 o posterior. **Dependencias:** el `go.mod` del módulo lista también módulos que solo usan sus propias pruebas (`testify`, `libopenapi-validator`, por el servidor falso que vive en el mismo módulo). No se compilan en el binario de quien integra el SDK, pero sí aparecen como requisitos en el grafo de módulos de su proyecto. La clave de API nunca se lee del entorno: pásela usted, desde su propia configuración o gestor de secretos (en los ejemplos, `loadAPIKey()`).

```go
import eidos "github.com/marrolabs/eidos-sdk/go"

client, err := eidos.NewClient(eidos.WithAPIKey(loadAPIKey()))
if err != nil {
	return err
}
```

`eidos.WithAPIKeyFunc` lee la clave en cada llamada (por ejemplo, de un llavero que el usuario puede cambiar); una función que devuelve texto vacío es un error, nunca una cabecera vacía. `client.WithAPIKey(otra)` devuelve un cliente hermano para probar una clave candidata. Las claves `eid_test_` operan en el ambiente de pruebas del SRI y las `eid_live_` en producción; `eidos.ModeOf(clave)` dice cuál es.

## Primera factura

```go
orderID := "pedido-0001" // derivado de SU documento, sin datos personales
reference := orderID
vat := "4"               // código de IVA; vea client.Catalogs.TaxRates

receipt, err := client.Invoices.Issue(ctx, eidos.InvoiceRequest{
	IssuerID:      issuerID,
	EmissionPoint: eidos.EmissionPointInput{Establishment: "001", Point: "001"},
	Reference:     &reference,
	Buyer: eidos.BuyerInput{
		IDType: eidos.IdentificationTypeFinalConsumer,
		ID:     "9999999999999",
		Name:   "CONSUMIDOR FINAL",
	},
	Items: []eidos.ItemInput{{
		Description: "Servicio de prueba",
		Quantity:    eidos.MustDecimal("1"),
		UnitPrice:   eidos.MustDecimal("10.00"),
		VATCode:     &vat,
	}},
	Payments: []eidos.PaymentInput{{Method: "01", Amount: eidos.MustDecimal("11.50")}},
}, &eidos.IssueOptions{IdempotencyKey: orderID, Wait: 10 * time.Second})
```

Dé siempre su propia `reference` y su propia `IdempotencyKey`, y **guárdelas antes de llamar**:

- La `IdempotencyKey` generada por el SDK (si usted no da una) solo protege dentro de una llamada: se reutiliza en cada reintento, pero se pierde si su proceso muere. Una clave suya, derivada de su documento, permite repetir la llamada más tarde y recibir el mismo comprobante. Va en `Error.IdempotencyKey` y `ConnectionError.IdempotencyKey`.
- La `reference` cubre lo que la clave no: más de 24 horas, otra clave u otro proceso. Es única por emisor y ambiente.
- No ponga datos personales (cédulas, nombres, correos) en la clave ni en la `reference`: aparecen en errores y registros.

**`409 reference_taken`.** Ya existe un comprobante con esa `reference`. El error trae su identificador:

```go
var apiErr *eidos.Error
if errors.Is(err, eidos.ErrReferenceTaken) && errors.As(err, &apiErr) {
	receipt, err = client.Receipts.Get(ctx, apiErr.ReceiptID)
}
```

**La respuesta de la emisión casi nunca trae el resultado del SRI.** El comprobante nace `pending` y el SRI tarda segundos; `Wait` (1 a 30 s) pide a Eidos retener la respuesta hasta que llegue a `authorized` o `rejected`, pero no lo garantiza. Para saber el resultado use `Receipts.Get` con pausas razonables, `Events.Iterate` o el webhook, nunca un bucle sin espera. Si repite una emisión con la misma clave, Eidos responde con la «primera foto»: el comprobante tal como estaba al aceptarse, con un estado que puede ser anterior al actual; consulte `Receipts.Get` para el estado de hoy. `Invoices.Preview` calcula los totales sin emitir (no envía `Idempotency-Key`).

Las demás emisiones (`CreditNotes`, `DebitNotes`, `Withholdings`, `DeliveryGuides`, `PurchaseSettlements`) tienen la misma forma: `Issue`, `Preview` y `Reissue`. `Reissue` con cuerpo `nil` reemite lo guardado, sin comprobar el tipo.

**Cancelar un comprobante.** `Receipts.Cancel(ctx, id)` cancela un comprobante que Eidos todavía no está enviando al SRI, para que no se envíe después. Devuelve el comprobante, que queda `rejected` con `CancelledAt`; se puede corregir y reemitir con `Reissue`, y conserva su número, salvo que su `Reissue.NewSequential` sea `true`: entonces toma uno nuevo al reemitir. Si ya no se puede cancelar, el error es `eidos.ErrInvalidState` y el miembro `reason` dice por qué (`sending`, `sent`, `authorized` o `rejected`):

```go
receipt, err := client.Receipts.Cancel(ctx, id)
var apiErr *eidos.Error
switch {
case err == nil:
	fmt.Println("cancelado:", receipt.CancelledAt)
case errors.As(err, &apiErr) && errors.Is(err, eidos.ErrInvalidState):
	reason, _ := apiErr.Member("reason") // JSON: "sending", "sent", "authorized" o "rejected"
	fmt.Println("ya no se puede cancelar:", string(reason))
default:
	return err
}
```

Repetir la cancelación es inocuo, así que el SDK la reintenta como una lectura. La anuncia el evento `receipt.cancelled` (`eidos.EventTypeReceiptCancelled`), **no** `receipt.rejected`: agréguelo a su webhook si quiere recibirlo. En las versiones anteriores a la 1.2.0, `AsReceiptStatusEvent` no reconoce ese evento y devuelve `ErrInvalidArgument`; el evento se sigue leyendo con `ParseEvent` y `DecodeData`.

## Errores

Todo error de la API es un `*eidos.Error` con `Status`, `Code`, `Title`, `Detail`, `RequestID` y, según el caso, `Errors` por campo, `RetryAfter`, `IdempotencyKey`, `ReceiptID`, `IssuerID` y `EmissionPointID`. Cada código tiene su valor para `errors.Is`:

```go
var apiErr *eidos.Error
switch {
case errors.Is(err, eidos.ErrInvalidAPIKey):
	// clave inválida o revocada
case errors.As(err, &apiErr):
	log.Printf("eidos %d %s (request_id %s)", apiErr.Status, apiErr.Code, apiErr.RequestID)
case err != nil:
	// ConnectionError (resultado desconocido), DecodeError, o su propio contexto cancelado
}
```

Cite el `RequestID` al pedir soporte. `(*Error).Member(nombre)` da cualquier miembro extra del `Problem`, también los que Eidos agregue después.

- `*eidos.ConnectionError`: no se supo el resultado (red, tiempo agotado). Para una emisión, repita con la misma `IdempotencyKey`.
- `*eidos.DecodeError`: la respuesta fue 2xx pero ilegible o inesperada. En una emisión, el comprobante existe y repetir con la misma clave lo devuelve. En otras llamadas no hay comprobante: puede ser una descarga con un `Content-Type` que no coincide, un 2xx que la operación no define (por ejemplo un `200` en un `DELETE`) o un cuerpo de más de 32 MiB; consulte el recurso con una lectura antes de repetir una escritura.
- Los errores locales (argumentos inválidos) envuelven `eidos.ErrInvalidArgument`.

## Reintentos

Por omisión, unos pocos reintentos con espera exponencial y fluctuación, con valores razonables (consulte `DefaultRetryPolicy()`; pueden afinarse entre versiones). Qué se repite:

- `429`: en todas las llamadas, esperando su `Retry-After` si no pasa de `MaxRetryAfter` (30 s); uno más largo se devuelve como error.
- `503`: en todas las llamadas, respetando `Retry-After` igual que el `429`; la subida de la firma solo ante `upload_busy`.
- `502` y `504`: en las lecturas (`GET`, `PUT`, `DELETE`, `Preview`, `Identifications.Validate`, `Receipts.Cancel`) y en las emisiones.
- `409 idempotency_in_progress`: solo en las emisiones, con la **misma** clave y los mismos bytes.
- Errores de red: en las lecturas y en las emisiones. Un `POST` sin clave (`Receipts.Email`, `Requeue`, `TestSMTP`, `Issuers.CreateEmissionPoint`, `WebhookEndpoints.Test`, `RetryDelivery`, crear webhook o emisor, `RequestCertificateUpload` y los demás `POST` que no sean de emisión, `Preview`, `Identifications.Validate` ni `Receipts.Cancel`), los `PATCH` y la subida de la firma **nunca** se repiten tras un error de red: el resultado es desconocido y repetir podría duplicar.
- Un `500` y los demás `4xx` no se repiten nunca.
- Un `DELETE` repetido tras un intento ambiguo (error de red, tiempo agotado del intento, `502` o `504`) que recibe `404` se da por hecho (devuelve éxito): el intento cuyo resultado se perdió ya lo borró. Un `404` en el primer intento sigue siendo `ErrNotFound`, y un `404` sin cuerpo `Problem` con el código `not_found` (el de un borde que desvía la ruta) también sigue siendo error.

Un corte de red mientras se lee el cuerpo de una respuesta exitosa (2xx) cuenta como un error de red de ese intento: las lecturas y las descargas (XML, RIDE) lo repiten, y la emisión también, con la misma clave y los mismos bytes (Eidos devuelve el mismo comprobante). Las demás llamadas (correo, reencolar, crear, pruebas, los `PATCH` como `Issuers.Update` y `Issuers.UpdateEmissionPoint`, y la subida de la firma) no lo repiten y devuelven `*ConnectionError`. Un cuerpo que supera el tope sigue siendo `*DecodeError`, sin reintento.

`eidos.WithRetryPolicy(eidos.RetryPolicy{})` apaga todo (útil si usted tiene su propia bandeja de salida).

`WithRetryPolicy` se valida en `NewClient` (error con `ErrInvalidArgument`): `MaxRetries` de 0 a 10, esperas de 0 a 1 hora y `BaseDelay` no mayor que `MaxDelay`. Con `MaxRetries` mayor que cero, una espera en cero toma el valor de `DefaultRetryPolicy` (sin pasar de `MaxDelay`). Un `Retry-After` solo acepta dígitos o una fecha HTTP; uno que no cabe en un entero cuenta como "por encima del tope". Si el plazo del contexto vence antes de que termine la espera de un reintento, se devuelve de inmediato el último `*eidos.Error` (con su `RetryAfter` y `RequestID`) en lugar de dormir hasta el plazo.

El texto de `(*Error).Error()` quita caracteres de control y de formato del título, el código y el `request_id` (que vienen del servidor) y los acota en longitud (su formato exacto no es parte de la promesa de compatibilidad); los campos de `*Error` conservan el valor original. Un cuerpo de error `application/json` que tiene forma de Problem se trata como Problem, y un BOM inicial se ignora. `Client.Do` con `out` y una respuesta `204` o vacía devuelve `nil` y no toca `out`.

## Sincronización por eventos

```go
cursor, stored := loadCursor(mode) // un cursor por modo: test y live son secuencias distintas
if !stored {
	// Primera vez, sin historia: parta del evento más reciente (0 si no hay
	// ninguno) y guárdelo YA, aunque sea 0; si no, la próxima corrida volvería a
	// pedir Last y se saltaría lo ocurrido entre medias.
	if cursor, err = client.Events.Last(ctx); err != nil {
		return err
	}
	saveCursor(mode, cursor)
}
for ev, err := range client.Events.Iterate(ctx, cursor, nil) {
	if err != nil {
		return err
	}
	handle(ev) // idempotente
	saveCursor(mode, ev.Sequence) // guárdelo después de procesar cada evento
}
```

Para distinguir eventos, compare `ev.Type` con las constantes generadas, una por webhook del contrato (`if ev.Type == eidos.EventTypeReceiptAuthorized { r, err := ev.Receipt() … }`); los accesores `ev.As<Esquema>()` (por ejemplo `ev.AsCertificateChangedEvent()`) decodifican los datos con su tipo.

`Iterate` entrega los eventos en orden ascendente y termina cuando no quedan más (no se queda escuchando: vuelva a llamarlo periódicamente). Eidos conserva los eventos 90 días. `Events.List` es la vista de lo reciente, para mirar, no para sincronizar.

## Webhooks

```go
func handler(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 5<<20)) // cuerpo crudo, antes de cualquier JSON
	if err != nil {
		http.Error(w, "cuerpo demasiado grande", http.StatusRequestEntityTooLarge)
		return
	}
	ev, err := webhooks.Verify(loadWebhookSecret(), r.Header.Get(webhooks.SignatureHeader), body, time.Now())
	if err != nil {
		http.Error(w, "firma inválida", http.StatusBadRequest)
		return
	}
	enqueue(ev) // trabajo después; descarte repetidos por ev.ID
	w.WriteHeader(http.StatusNoContent)
}
```

`webhooks.Verify` exige los bytes crudos (no un objeto ya interpretado), compara en tiempo constante, tolera 5 minutos de diferencia (`webhooks.Tolerance`, según el protocolo) y no decodifica la llave de base64. Errores: `ErrMissingSecret`, `ErrMalformedHeader`, `ErrTimestamp`, `ErrSignature`, `ErrBody`. Lo que le toca a usted: las entregas son «al menos una vez», así que descarte repetidos por `id`; ordene por `Sequence`; responda 2xx en menos de 10 segundos y haga el trabajo después; no registre la firma ni el cuerpo.

### Uso intenso y límites de Eidos

Eidos limita por cuenta (por ejemplo 120 peticiones por minuto), por emisor (10 enlaces de subida de firma por hora) y en operaciones puntuales (5 pruebas de SMTP por minuto); al pasarse responde `429` con `Retry-After`. Con la política por omisión (`DefaultRetryPolicy()`: pocos reintentos y un tope para `Retry-After`) una ráfaga larga devolverá `429` intermitentes como `*eidos.Error` con `RetryAfter`. Para un proceso por lotes: limite su propia concurrencia (unas pocas emisiones a la vez) y, si prefiere esperar en vez de fallar, suba `MaxRetryAfter` y `MaxRetries` con `WithRetryPolicy` (el plazo del contexto sigue mandando) o reintente usted mismo al recibir `ErrRateLimited` esperando `RetryAfter`.

## Modelos

`SMTPSettings.LastTest` es un puntero: `nil` significa que esa configuración nunca se probó (el contrato lo publica como `null`); si no es `nil`, es el resultado de la última prueba.

`SMTPSettings.PausedAt` y `PausedReason` también son punteros: `nil` mientras Eidos envía con esa configuración. Si el servidor de correo rechaza las credenciales varias veces seguidas, Eidos la pone en pausa y los dos traen desde cuándo y el motivo (`smtp_auth_failed`, `smtp_oauth_revoked` o `smtp_oauth_rejected`); mientras tanto, enviar un correo da `eidos.ErrSMTPCredentialsRejected`. Se reanuda al guardar una contraseña o un `refresh_token` nuevos, o con una prueba enviada.

Cada esquema del contrato es un tipo de `eidos` con su nombre en Go: las siglas van en mayúsculas, también las del SRI (`IssuerID`, `UploadURL`, `RUC`, `SRIAuthorizationLookup`, `VATCode`, `Totals.ICE`, `ReceiptLinks.RIDE`), y cada constante de una enumeración lleva el nombre de su tipo como prefijo (`eidos.LicenseTierTrial`, `eidos.WaitBodyReasonQueued`).

Los esquemas que la fachada reemplaza con sus propios tipos no se exportan: `EventObject` (y sus enumeraciones) es `eidos.Event`; `ReceiptList`, `IssuerList`, `EventList` y `WebhookDeliveryList` son `eidos.Page[T]`, y `LogoRequest` lo arma `Issuers.PutLogo`.

Las listas y mapas opcionales de los cuerpos son valores, no punteros (`Metadata map[string]string`, `AdditionalFields []AdditionalFieldInput`): `nil` y vacío se omiten del JSON. Eidos da el mismo sentido a una lista o un mapa ausente y a uno vacío; por ejemplo, una nota de crédito re-emitida sin `Items` (o con `Items` vacío) es por el total de la factura, y el cuerpo de una re-emisión reemplaza el documento entero, sin mezclarse con el guardado.

Las fechas del contrato (`format: date`, como `Receipt.IssueDate` o `License.LastDay`) son `eidos.Date`: un día del calendario sin hora ni zona, que se lee y se escribe exactamente como `"AAAA-MM-DD"` (rechaza `2026-02-30` y cualquier hora). Se crean con `eidos.ParseDate`, `eidos.NewDate(2026, time.December, 21)` o `eidos.DateOf(t)` (la fecha de `t` en su propia zona; la hora cero `time.Time{}` y los años fuera de 1..9999 son un error); `d.Time()` da la medianoche UTC y dos `Date` se comparan con `==`. El valor cero no es una fecha (`d.IsZero()`) y no se puede escribir como JSON; por eso las fechas opcionales o anulables de los modelos son `*Date`. Una fecha obligatoria de una petición (`ModifiedDocumentInput.Date`, `SupportDocumentInput.Date`, `TransportStart`…) que se deja en cero falla en local, sin enviar nada, con un error que envuelve `ErrInvalidArgument` y `ErrDateSyntax`.

El modo y el ambiente son un mismo tipo en toda la API: `eidos.Mode` (`ModeTest`, `ModeLive`), el que da `eidos.ModeOf(clave)` y el de `Event.Mode` y de cada recurso, y `eidos.Environment` (`EnvironmentPruebas`, `EnvironmentProduccion`). El tipo y el estado de un comprobante son `eidos.ReceiptType` (`ReceiptTypeInvoice`, `ReceiptTypeCreditNote`, …) y `eidos.ReceiptStatus` (`ReceiptStatusPending`, `ReceiptStatusSent`, `ReceiptStatusAuthorized`, `ReceiptStatusRejected`).

Los filtros de `Receipts.List` y `Receipts.All` usan esos tipos y `Date`; lo que se deja en cero no se envía:

```go
desde, err := eidos.NewDate(2026, time.December, 1)
if err != nil {
	return err
}
for r, err := range client.Receipts.All(ctx, &eidos.ReceiptListParams{
	Type:        eidos.ReceiptTypeInvoice,
	Status:      eidos.ReceiptStatusAuthorized,
	CreatedFrom: desde, // días de Ecuador, inclusive; CreatedTo queda sin fijar
}) {
	if err != nil {
		return err
	}
	fmt.Println(r.Number, r.Totals.Total)
}
```

## Decimales

Los montos son `eidos.Decimal`: conservan su texto exacto (`"12.50"` sigue siendo `"12.50"`) y viajan como texto JSON. `eidos.ParseDecimal` solo acepta `-?[0-9]+(\.[0-9]+)?` (su error envuelve `eidos.ErrInvalidArgument` y `eidos.ErrDecimalSyntax`). Un `Decimal` no se compara con `==` (no compila: compararía textos, y `"1.5"` y `"1.50"` son el mismo número); use `d.Equal(e)`, `d.Cmp(e)` y `d.IsZero()`, que comparan números. Para operar, `d.Shopspring()` da un `shopspring/decimal`. Nunca use `float64` para dinero.

## Lo que el SDK no hace

- No registra nada: ni la clave, ni cabeceras, ni cuerpos, ni el enlace de subida de la firma. Los errores no incluyen cuerpos ni URL. Imprimir un cliente (`%v`, `%+v`, `slog`, `json`) muestra solo su modo.
- No reintenta un `POST` que no sea de emisión, `Preview` ni `Identifications.Validate` tras un error de red (los que sí se repiten son lecturas que usan `POST`, o llevan clave).
- No lee variables de entorno para su configuración (ni la clave, ni la URL base). El transporte por omisión, como el de `net/http`, sí respeta las variables estándar de proxy (`HTTPS_PROXY`, `NO_PROXY`); para evitarlo, pase con `eidos.WithHTTPClient` un `http.Client` cuyo `http.Transport` tenga `Proxy: nil`.
- Valida en local los topes publicados: `Limit` de 1 a 100 en toda lista (0 lo deja sin fijar) y logo de hasta 200 KB; si no se cumplen, `ErrInvalidArgument` sin enviar nada.
- Valida cada identificador de ruta antes de enviar (`ErrInvalidArgument` si está vacío, es `.` o `..`, o lleva `/`, `?`, `#`, `%`, espacios o caracteres de control), así que un id armado con datos de un usuario final no cambia de ruta.
- No arma rutas a partir de texto escapado: los métodos de los servicios validan cada id (ver arriba) y `Client.Do` (para una ruta que aún no tenga servicio) solo acepta rutas `/v1/…` literales, sin `..`, `%`, consulta ni fragmento; los parámetros van en `Request.Query`.
- No sigue redirecciones, y envía `Authorization` solo a la URL base (`https`, salvo bucle local).
- No acepta `IdempotencyKey` en métodos que no sean `POST`, ni en `POST` fuera de las rutas de emisión (`/v1/invoices`, `/v1/credit-notes`, `/v1/debit-notes`, `/v1/withholdings`, `/v1/delivery-guides`, `/v1/purchase-settlements` y `/v1/receipts/{id}/reissue`), donde Eidos sí deduplica por esa clave, ni en `/v1/certificate-uploads/`: la firma solo se sube con `Issuers.UploadCertificate`, que además limpia de sus errores el enlace, la clave del `.p12` y el cuerpo.

Para trazas, envuelva su propio `http.Client` (con un `http.RoundTripper` suyo) y páselo con `eidos.WithHTTPClient`: el SDK lo copia y no modifica el suyo. Qué registra ese transporte es responsabilidad suya: no deje salir `Authorization` ni cuerpos.

**Atención con la subida de la firma:** el enlace de subida es una credencial y viaja en la ruta de `PUT /v1/certificate-uploads/{enlace}`. Un `http.Client` o `http.RoundTripper` suyo que registre URLs (otelhttp, `httputil.DumpRequestOut`, un logger) guardaría ese enlace en sus trazas. Recomendación: no trace esa llamada (use para `Issuers.UploadCertificate` un cliente sin ese transporte) o filtre la ruta `/v1/certificate-uploads/` en su exportador.

## Compatibilidad

Desde la 1.0.0 el módulo sigue [SemVer](https://semver.org/lang/es/):

- **Parche** (`1.0.x`): corrige errores; no cambia la API.
- **Menor** (`1.x.0`): sincroniza el contrato de Eidos y agrega API sin romper la existente. `scripts/apicheck` lo comprueba con `apidiff` contra la última versión 1.x publicada: compara todo el módulo, también los tipos generados que la fachada reexporta con alias (sus campos son API pública), pero de lo generado solo cuentan los nombres que la API pública alcanza, calculados sobre la versión publicada (lo que queda fuera de `internal/gen` cuenta siempre); deja pasar métodos nuevos o cambiados de las interfaces del cliente generado, si alguna fuera alcanzable y el valor de `Version` y `ContractSHA256`.
- **Incompatible**: solo con una ruta mayor nueva, `github.com/marrolabs/eidos-sdk/go/v2`.

Quedan **fuera de la promesa** (pueden cambiar en una versión menor o de parche):

- Valores nuevos en enumeraciones y códigos de error nuevos: maneje con gracia los valores que no conozca (un `default` en cada `switch`).
- Literales de estructura sin nombres de campo (`eidos.Totals{...}` por posición): use siempre campos con nombre. Tampoco se promete que una estructura siga siendo comparable con `==`.
- Los textos exactos de los errores y el resultado de `String()`; compare con `errors.Is`/`errors.As`, no con texto.
- Los nombres que muestra `%T` de los tipos que son alias de los generados.
- La versión mínima de Go: sigue a la versión más antigua que Go mantiene.
- Los detalles de tiempo de los reintentos (esperas, fluctuación, valores de `DefaultRetryPolicy()`).

## Versión del contrato

`eidos.ContractSHA256` es el SHA-256 del contrato (`openapi/v1.json`) con que se generó esta versión; `eidos.Version` es la del SDK. Una función nueva de `/v1` llega al SDK después de desplegarse en Eidos. Con `scripts/check-contract` se sabe si Eidos cambió el contrato.

## Desarrollo

```sh
scripts/verify            # generate --check, formato, build, vet, staticcheck, pruebas con -race (cobertura mínima 80 %), govulncheck, apicheck, gitleaks
scripts/verify --go       # solo Go
scripts/apicheck           # la API de Go (con los tipos generados detrás de los alias) frente a la última 1.x publicada (apidiff): solo se puede agregar
scripts/sync-openapi      # baja el contrato y los vectores en vivo y actualiza openapi/SOURCE.json
scripts/generate          # regenera go/internal/gen y los *_gen.go (herramientas fijadas en tools/go.mod)
scripts/check-contract    # 0 al día, 1 cambió, 2 sin red
scripts/release-go X.Y.Z [--dry-run]
```

No hay GitHub Actions: la verificación y la publicación son locales. La prueba contra la API real (`go test -tags eidosreal -run TestReal`) es opcional y exige un archivo de clave de pruebas fuera del repositorio (`EIDOS_SDK_TEST_KEY_FILE`) y un emisor de prueba (`EIDOS_SDK_TEST_ISSUER`); se niega con una clave `eid_live_`.

La sección de TypeScript llegará con su propio paquete.

## Seguridad y licencia

Vea [`SECURITY.md`](SECURITY.md) para reportar una vulnerabilidad. Licencia MIT.
