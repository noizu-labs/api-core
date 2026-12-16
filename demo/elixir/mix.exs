defmodule ApiCoreDemo.MixProject do
  use Mix.Project

  def project do
    [
      app: :api_core_demo,
      version: "0.1.0",
      elixir: "~> 1.15",
      start_permanent: false,
      deps: deps()
    ]
  end

  def application do
    [extra_applications: [:logger, :crypto], mod: {ApiCoreDemo.Application, []}]
  end

  defp deps do
    [
      {:noizu_api_core, path: "../../elixir"},
      {:bandit, "~> 1.5"}
    ]
  end
end
