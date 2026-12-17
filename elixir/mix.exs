defmodule NoizuApiCore.MixProject do
  use Mix.Project

  def project do
    [
      app: :noizu_api_core,
      version: "0.4.0",
      elixir: "~> 1.15",
      start_permanent: false,
      deps: deps(),
      description: description(),
      package: package()
    ]
  end

  def application do
    [extra_applications: [:logger, :crypto]]
  end

  defp deps do
    [
      {:jason, "~> 1.4"},
      # Server adapter (NoizuApiCore.Plug.*) — v1 ships plug as a hard dep.
      {:plug, "~> 1.16"},
      {:telemetry, "~> 1.0"},
      # Optional integrations: the modules that use them compile only when
      # the dependency is present in the host application.
      {:req, "~> 0.5", optional: true},
      {:ecto, "~> 3.10", optional: true}
    ]
  end

  defp description do
    "One JSON envelope for every API response: structs, JSON codecs, builders, " <>
      "the error-code catalog and validators for the api-core response format " <>
      "defined in SPEC.md."
  end

  defp package do
    [
      name: "noizu_api_core",
      files: ~w(lib mix.exs),
      maintainers: ["Keith Brings"],
      licenses: ["MIT"],
      links: %{"GitHub" => "https://github.com/noizu-labs/api-core"}
    ]
  end
end
