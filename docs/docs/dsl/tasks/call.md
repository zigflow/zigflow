# Call

The Call task allows you to make calls to external services.

## When to use this

Use Call when your workflow needs to:

- Make an HTTP request to an external API
- Call an operation defined in an OpenAPI document
- Invoke a Temporal activity on another task queue
- Call a gRPC service

## Properties

| Name | Type | Required | Description |
| --- | :---: | :---: | --- |
| call | `string` | `yes` | The name of the function to call. One of `activity`, `grpc`, `http` or `openapi`. |
| with | `map` | `no` | A name/value mapping of the parameters to call the function with |

## Activity

Call an external [Temporal activity](https://docs.temporal.io/activities) running
on a separate [Task Queue](https://docs.temporal.io/task-queue#task-queue) within
the same namespace.

To use this, the `call` property must equal `activity`.

### Properties {/*#activity-properties*/}

| Name | Type | Required | Description |
| --- | :---: | :---: | --- |
| name | `string` | `yes` | The activity name to call. |
| arguments | `any[]` | `no` | The arguments to pass to the activity. These are interpolated through the state. |
| taskQueue | `string` | `yes` | The task queue where the activity is running. |

### Example {/*#activity-example*/}

```yaml
document:
  dsl: 1.0.0
  taskQueue: zigflow
  workflowType: external-activity-call
  version: 0.0.1
do:
  - captureInput:
      set:
        requestedUserId: ${ $input.userId }
        requestId: ${ uuid }
  - fetchProfile:
      call: activity
      with:
          name: activitycall.FetchProfile
          arguments:
            - ${ $data.requestedUserId }
            - ${ $data.requestId }
          taskQueue: activity-call-worker
```

## gRPC

Call an external resource via gRPC. To use this, the `call` property must equal
`grpc`.

### Properties {/*#grpc-properties*/}

| Name | Type | Required | Description |
| --- | :---: | :---: | --- |
| proto.endpoint | `string` | `yes` | The proto resource that describes the gRPC service to call.. |
| service.name | `string` | `yes` | The name of the gRPC service to call. |
| service.host | `string` | `yes` | The hostname of the gRPC service to call. |
| service.port | `integer` | `no` | The port number of the gRPC service to call. |
| method | `string` | `yes` | The name of the gRPC service method to call. |
| arguments | `map` | `no` | A name/value mapping of the method call's arguments, if any. |

### Example {/*#grpc-example*/}

```yaml
document:
  dsl: 1.0.0
  taskQueue: zigflow
  workflowType: external-activity-call
  version: 0.0.1
do:
  - greet:
      call: grpc
      with:
        proto:
          endpoint: file:///go/app/examples/external-calls/grpc/basic/proto/basic/v1/basic.proto
        service:
          name: providers.v1.BasicService
          host: grpc
          port: 3000
        method: Command1
        arguments:
          input: hello world
```

## HTTP

Call an external resource via HTTP. To use this, the `call` property must equal
`http`.

### Properties {/*#http-properties*/}

| Name | Type | Required | Description |
| --- | :---: | :---: | --- |
| method | `string` | `yes` | The HTTP request method. |
| endpoint | `string`\|[`endpoint`](https://github.com/open-workflow-specification/specification/blob/main/dsl-reference.md#endpoint) | `yes` | An URI or an object that describes the HTTP endpoint to call. |
| headers | `map` | `no` | A name/value mapping of the HTTP headers to use, if any. |
| body | `any` | `no` | The HTTP request body, if any. *Encoded to match the declared `Content-Type` — see [Gotchas](#gotchas).* |
| query | `map[string, any]` | `no` | A name/value mapping of the query parameters to use, if any. |
| output | `string` | `no` | The http call's output format.<br />*Supported values are:*<br />*- `raw`, which output's the base-64 encoded [http response](https://github.com/open-workflow-specification/specification/blob/main/dsl-reference.md#http-response) content, if any.*<br />*- `content`, which outputs the content of [http response](https://github.com/open-workflow-specification/specification/blob/main/dsl-reference.md#http-response), possibly deserialized.*<br />*- `response`, which outputs the [http response](https://github.com/open-workflow-specification/specification/blob/main/dsl-reference.md#http-response).*<br />*Defaults to `content`.* |
| redirect | `boolean` | `no` | Specifies whether redirection status codes (`300–399`) should be treated as errors.<br />*If set to `false`, runtimes must raise an error for response status codes outside the `200–299` range.*<br />*If set to `true`, they must raise an error for status codes outside the `200–399` range.*<br />*Defaults to `false`.* |

### Example {/*#http-example*/}

```yaml
document:
  dsl: 1.0.0
  taskQueue: zigflow
  workflowType: call-http
  version: 0.0.1
do:
  - getUser:
      call: http
      with:
        method: get
        endpoint: https://jsonplaceholder.typicode.com/users/2
```

## OpenAPI

Call an operation by its `operationId`. Set `call` to `openapi`. The worker
fetches the JSON or YAML document over HTTP(S) inside the activity, then sends
the operation's HTTP request. Swagger 2.0 and OpenAPI 3.0/3.1 are supported
within the limits below. No network access occurs during workflow validation.

### Properties {/*#openapi-properties*/}

| Name | Type | Required | Description |
| --- | :---: | :---: | --- |
| document.endpoint | `string`\|`endpoint` | `yes` | HTTP(S) location of the OpenAPI document. |
| operationId | `string` | `yes` | A unique operation ID in the document. |
| parameters | `map` | `no` | Parameter names and values. Locations come from the document. |
| authentication | `object` | `no` | Not supported. Setting this field raises a validation error. |
| output | `string` | `no` | `content` (default), `response` or base64-encoded `raw`, as for HTTP calls. |
| redirect | `boolean` | `no` | Follow API redirects when `true`. Defaults to `false`, as for HTTP calls. |

Scalar path, query, header and cookie parameters use their default OpenAPI
serialisation. Path and query values are URL-escaped. Operation parameters
override path-level parameters with the same name and location. Missing required
parameters and unknown parameter names are errors.

For Swagger 2.0, pass a JSON body under the name of the `in: body` parameter.
For OpenAPI 3, Zigflow maps `parameters.body` to the operation's `requestBody`.
There is no separate `with.body` field. Only `application/json` request bodies
are supported. A parameter named `body` cannot coexist with an OpenAPI 3
`requestBody`.

OpenAPI 3 uses the first server from the operation, path or document, in that
order, defaulting to `/`. Relative server URLs resolve against the document URL.
Swagger 2.0 uses `host`, `basePath` and the first declared scheme, falling back
to the document's host and scheme.

### Example {/*#openapi-example*/}

```yaml
document:
  dsl: 1.0.0
  taskQueue: zigflow
  workflowType: call-openapi
  version: 0.0.1
do:
  - findPets:
      call: openapi
      with:
        document:
          endpoint: https://petstore.swagger.io/v2/swagger.json
        operationId: findPetsByStatus
        parameters:
          status: available
        output: content
```

### Limits {/*#openapi-limits*/}

- Authentication policies, including document endpoint authentication, are
  rejected. No credentials are inferred from OpenAPI security schemes.
- Path, parameter and request-body `$ref` resolution, server variables,
  non-default parameter styles, array/object parameters, `allowReserved`,
  parameter `content`, form data and multipart bodies are not supported.
  Unsupported request constructs raise explicit errors.
- Request and response schemas are not validated. Schema `$ref` values are
  not followed. Document validation checks the version and request constructs,
  not the entire OpenAPI specification.
- The document must return a successful response without redirection.
  `redirect` applies to the operation request, not the document download.
- The document is fetched on each activity attempt. Pin its URL to an immutable
  version if retries must use the same API definition.
- Use trusted documents and restrict worker network access. The document's
  server URLs determine where the worker sends requests.

## Gotchas

**`with` is evaluated before the activity is scheduled.** The activity receives,
and the Temporal history records, the resolved values; only expressions that
read `$data.activity` are evaluated by the activity. See
[Activity inputs](/docs/concepts/data-and-expressions#activity-inputs).

**The request body is encoded for the declared `Content-Type`.** A `body` given
as a mapping is form-encoded when the headers declare
`application/x-www-form-urlencoded`, and sent as JSON otherwise. A `body` given
as a string is sent verbatim under any non-JSON media type, so pre-encoded and
XML payloads are not JSON-quoted.

Header lookup is case-insensitive, and form keys are sorted so the output is
deterministic.

**HTTP errors raise by default.** Responses outside the success range raise an error.

By default, Zigflow classifies HTTP response codes as follows:

- `200–299`: success
- `300–399`: non-retryable error when `redirect: false`
- `408` and `429`: retryable error
- `400–499`: non-retryable error by default
- `500–599`: retryable error by default
- `501`: non-retryable error

When `redirect: true`, redirects are followed by the HTTP client, so `3xx`
responses are typically not returned to the workflow. A remaining `3xx`
response, such as `304`, is treated as successful.

Retryable errors use the task's Temporal retry policy. Non-retryable errors fail
immediately unless handled in a `try` task.

When a retryable HTTP response includes a valid `Retry-After` header, Zigflow
delays the next retry until the requested time instead of using the normal retry
backoff.

`Retry-After` delays are not capped by Zigflow. Use Temporal timeout settings,
such as `ScheduleToCloseTimeout`, to enforce a maximum execution time.

### SDK metrics {/*#sdk-metrics*/}

Activity-dispatching tasks (`call: http`, `call: grpc`, `call: openapi`, and
`run:` tasks of type Container, Script and Shell) are each registered on their
worker under a name derived from the task's path from the workflow root. For a
task at the top of a workflow's `do:` list, the registered name is
`<workflowType>.<taskName>` (for example `call-http.getUser`). For
nested tasks, the path includes each parent's name, so a task `step`
inside a `for:` task `loop` registers as `<workflowType>.loop.step`.
Try bodies use `try` and `catch` as path segments to disambiguate the
two scopes.

Temporal's SDK metrics use the registered name for the `activity_type`
label, so individual tasks can be attributed in dashboards and alerts
without colliding when sibling scopes happen to reuse a leaf name.
`run.workflow` is a child workflow and is not affected.

**Activity names are case-sensitive.** The `name` field in an activity call
must exactly match the name the activity was registered with on the remote
worker.

**gRPC proto files must be accessible.** The `proto.endpoint` path must be
readable by the Zigflow worker process at runtime.

## Related pages

- [Try](/docs/dsl/tasks/try): handling HTTP and activity errors
- [Raise](/docs/dsl/tasks/raise): raising explicit errors
- [Concepts: error handling and retries](/docs/concepts/error-handling-and-retries):
  retry policy configuration
- [Examples: HTTP call](/docs/examples/http-call): practical walkthrough
- [Examples: error handling](/docs/examples/error-handling):
  catching HTTP errors
