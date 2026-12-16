defmodule NoizuApiCore.Controller do
  @moduledoc """
  Controller helpers on a plain `Plug.Conn` (contract 0.3 section 3.4); no
  Phoenix dependency.
  """

  @doc "Render `envelope` on `conn`; same options as `NoizuApiCore.Plug.Render.render/3`."
  @spec render_envelope(Plug.Conn.t(), NoizuApiCore.Envelope.t(), keyword) :: Plug.Conn.t()
  def render_envelope(conn, envelope, opts \\ []),
    do: NoizuApiCore.Plug.Render.render(conn, envelope, opts)
end

defmodule NoizuApiCore.FallbackController do
  @moduledoc """
  A Phoenix `action_fallback` target that renders every error value as a
  failure envelope (contract 0.3 section 3.4):

      action_fallback NoizuApiCore.FallbackController

  Handled: `{:error, %Ecto.Changeset{}}` (when Ecto is loaded),
  `{:error, %NoizuApiCore.Problem{}}`, `{:error, %NoizuApiCore.Error{}}`,
  `{:error, :not_found}`, `{:error, "catalog.code"}`; anything else renders
  `internal.error`.

  The envelope `meta.api_version` comes from `conn.assigns.api_core_api_version`,
  else `config :noizu_api_core, api_version: "..."`, else `"unversioned"`.
  """

  alias NoizuApiCore.{Build, Error}

  @doc false
  def init(opts), do: opts

  @doc false
  if Code.ensure_loaded?(Ecto.Changeset) do
    def call(conn, {:error, %Ecto.Changeset{} = changeset}),
      do: respond(conn, NoizuApiCore.Changeset.to_issues(changeset))
  end

  def call(conn, {:error, error}), do: respond(conn, [Error.to_problem(error)])
  def call(conn, _other), do: respond(conn, [Error.to_problem(:unknown)])

  defp respond(conn, issues) do
    meta = Build.meta(conn, api_version: api_version(conn))
    envelope = Build.failure("error", nil, issues: issues, meta: meta)
    NoizuApiCore.Plug.Render.render(conn, envelope)
  end

  defp api_version(conn) do
    Map.get(conn.assigns, :api_core_api_version) ||
      Application.get_env(:noizu_api_core, :api_version) || "unversioned"
  end
end
