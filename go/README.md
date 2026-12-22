# SDK de Eidos para Go

Cliente de Go para la API de facturación electrónica `/v1` de [Eidos](https://docs.eidos.marrolabs.com) (Marro Labs, SRI de Ecuador).

```sh
go get github.com/marrolabs/eidos-sdk/go
```

```go
client, err := eidos.NewClient(eidos.WithAPIKey(loadAPIKey()))
if err != nil {
	return err
}
status, err := client.Status.Get(ctx)
```

- Requiere Go 1.26 o posterior (la mínima sigue a la versión de Go más antigua que se mantiene). Estable desde la 1.0.0 (SemVer): vea «Compatibilidad» en el README del repositorio.
- Los montos son `eidos.Decimal` (texto exacto), nunca `float64`.
- Los `POST` de emisión llevan `Idempotency-Key`; dé la suya y guárdela antes de llamar.
- El SDK no registra nada ni lee variables de entorno para su configuración (el transporte por omisión respeta las de proxy, como `net/http`).
- Verificación de webhooks: paquete `github.com/marrolabs/eidos-sdk/go/webhooks`.

La guía completa (primera factura, errores, sincronización por eventos, webhooks, reintentos) está en el [README del repositorio](https://github.com/marrolabs/eidos-sdk#readme). Los cambios, en [`CHANGELOG.md`](CHANGELOG.md). Licencia MIT.
