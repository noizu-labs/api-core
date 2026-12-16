defmodule NoizuApiCoreTest do
  use ExUnit.Case, async: true

  alias NoizuApiCore.{
    Arg,
    BatchItem,
    Build,
    Envelope,
    Meta,
    Problem,
    RequestMeta,
    Resource,
    Validate
  }

  @fixtures_dir Path.expand("../../fixtures", __DIR__)
  @goldens ~w(list-success validation-failure dependency-unavailable batch-partial)

  describe "golden fixtures" do
    test "every golden envelope decodes, re-encodes and round-trips to the original JSON" do
      for name <- @goldens do
        original = read_json("#{name}.json")
        decoded = Envelope.from_json(original)

        assert Jason.decode!(Jason.encode!(decoded)) == original,
               "round-trip mismatch for #{name}.json"
      end
    end

    test "every golden envelope passes validation" do
      for name <- @goldens do
        assert {:ok, _} = Validate.validate(read_json("#{name}.json")),
               "validation failed for #{name}.json"
      end
    end

    test "the problem-json golden round-trips as a Problem, keeping RFC 9457 extension members" do
      original = read_json("problem-json.json")
      decoded = Problem.from_json(original)

      assert decoded.extra == %{
               "detail" => original["detail"],
               "request_id" => original["request_id"]
             }

      assert Jason.decode!(Jason.encode!(decoded)) == original
    end
  end

  describe "invalid fixtures" do
    test "each invalid fixture fails validation with a finding citing the manifest section" do
      manifest = read_json("invalid/manifest.json")

      for {file, entry} <- manifest do
        assert entry["expect"] == "reject"
        assert {:error, findings} = Validate.validate(read_json("invalid/#{file}"))

        expected_section =
          Enum.at(Regex.run(~r/section (\d+(?:\.\d+)?)/, entry["reason"]) || [], 1)

        sections = Enum.map(findings, & &1.section)

        assert expected_section in sections,
               "expected a finding citing section #{expected_section} for #{file}, got: #{inspect(findings)}"
      end
    end
  end

  describe "builders" do
    test "kind derivation" do
      assert Build.kind_for(:one, "user") == "user"
      assert Build.kind_for(:list, "user") == "list<user>"
      assert Build.kind_for(:batch, "user") == "batch<user>"
    end

    test "failure enforces data nil with ArgumentError (section 6)" do
      assert_raise ArgumentError, ~r/data: nil/, fn ->
        Build.failure("error", %Resource{kind: "user", ref: "ref.user.1", version: "1"},
          issues: [],
          meta: meta()
        )
      end

      env = Build.failure("error", nil, issues: [too_long_problem()], meta: meta(), status: 422)
      assert env.outcome == :failure
      assert env.data == nil
      assert env.kind == "error"
      assert {:ok, _} = Validate.validate(env)
    end

    test "batch rollup: partial batch gets 200 and a batch.partial_failure problem with counts" do
      items = [ok_item(0, 201), failed_item(1, 409)]
      env = Build.batch(items, meta())

      assert env.outcome == :partial
      assert env.status == 200
      assert env.kind == "batch<user>"

      assert [%Problem{code: "batch.partial_failure"} = issue] = env.issues
      assert issue.args["failed"] == %Arg{t: nil, v: 1}
      assert issue.args["total"] == %Arg{t: nil, v: 2}
      assert issue.message == "1 of 2 items failed"

      assert {:ok, _} = Validate.validate(env)
    end

    test "batch rollup: all success, all failed shared status, all failed mixed status" do
      env = Build.batch([ok_item(0, 201), ok_item(1, 201)], meta())
      assert env.outcome == :success
      assert env.status == 200
      assert env.issues == []
      assert {:ok, _} = Validate.validate(env)

      env = Build.batch([failed_item(0, 409), failed_item(1, 409)], meta())
      assert env.outcome == :failure
      assert env.status == 409
      assert {:ok, _} = Validate.validate(env)

      env = Build.batch([failed_item(0, 404), failed_item(1, 409)], meta())
      assert env.outcome == :failure
      assert env.status == 422
    end

    test "new_problem defaults category, status, retryable and title from the catalog" do
      problem =
        Build.new_problem("validation.too_long", message: "name must be at most 64 characters")

      assert problem.type == problem.code
      assert problem.code == "validation.too_long"
      assert problem.category == "validation"
      assert problem.status == 422
      assert problem.retryable == false
      assert problem.title == "Invalid input"
      assert problem.template == "{field} must be at most {max, number} characters"

      rate_limit =
        Build.new_problem("rate_limit.exceeded", message: "slow down", retry_after_s: 30)

      assert rate_limit.status == 429
      assert rate_limit.retryable == true
      assert rate_limit.retry_after_s == 30

      # The catalog marks internal.error "Maybe" (nil): the default is false.
      internal = Build.new_problem("internal.error", message: "boom")
      assert internal.status == 500
      assert internal.retryable == false

      assert_raise ArgumentError, ~r/unknown problem code/, fn ->
        Build.new_problem("not.a.code", message: "m")
      end
    end
  end

  describe "arg and resource round-trips" do
    test "typed args round-trip through the {t, v} shape" do
      raw = %{"t" => "datetime", "v" => "2026-12-31T00:00:00Z"}
      arg = Arg.from_json(raw)
      assert arg == %Arg{t: :datetime, v: "2026-12-31T00:00:00Z"}
      assert Jason.decode!(Jason.encode!(arg)) == raw
    end

    test "raw args round-trip as bare values and ref strings keep the ref. prefix" do
      assert %Arg{t: nil, v: "ada"} = Arg.from_json("ada")
      assert Jason.decode!(Jason.encode!(Arg.from_json("ada"))) == "ada"
      assert Arg.ref_string?("ref.user.u_1")
      refute Arg.ref_string?("user.u_1")
    end

    test "resource extra fields round-trip so domain members survive a decode/encode cycle" do
      raw = %{
        "kind" => "user",
        "ref" => "ref.user.u_8Hk2p",
        "version" => "17",
        "name" => "Ada",
        "tags" => ["a"]
      }

      resource = Resource.from_json(raw)
      assert resource.kind == "user"
      assert resource.ref == "ref.user.u_8Hk2p"
      assert resource.extra == %{"name" => "Ada", "tags" => ["a"]}
      assert Jason.decode!(Jason.encode!(resource)) == raw
    end

    test "a batch item resource that carries id instead of ref survives the round-trip (section 16.4 quirk)" do
      raw = %{"kind" => "user", "id" => "u_1aB2c", "version" => "1"}
      resource = Resource.from_json(raw)
      assert resource.ref == nil
      assert resource.extra == %{"id" => "u_1aB2c"}
      assert Jason.decode!(Jason.encode!(resource)) == raw
    end
  end

  describe "validation rules" do
    test "validate accepts an Envelope struct via its own JSON" do
      env =
        Build.success("user", %Resource{kind: "user", ref: "ref.user.u_1", version: "1"}, meta())

      assert {:ok, _} = Validate.validate(env)
    end

    test "validate rejects a non-envelope value" do
      assert {:error, [%{rule: :not_an_object, section: "4"}]} = Validate.validate("nope")
    end
  end

  defp read_json(relative_path) do
    @fixtures_dir
    |> Path.join(relative_path)
    |> File.read!()
    |> Jason.decode!()
  end

  defp meta do
    %Meta{
      request: %RequestMeta{
        id: "7Xq9mPz2KcB4",
        received_at: "2026-12-16T07:37:00Z",
        duration_ms: 12
      },
      cache: nil,
      api_version: "2026-12-01",
      locale: "en"
    }
  end

  defp too_long_problem do
    Build.new_problem("validation.too_long",
      message: "name must be at most 64 characters",
      args: %{"field" => "name", "max" => 64},
      pointer: "/name"
    )
  end

  defp ok_item(index, status) do
    %BatchItem{
      index: index,
      outcome: :success,
      status: status,
      data: %Resource{kind: "user", ref: "ref.user.u_#{index}", version: "1"},
      issues: []
    }
  end

  defp failed_item(index, status) do
    %BatchItem{
      index: index,
      outcome: :failure,
      status: status,
      data: nil,
      issues: [
        Build.new_problem("conflict.duplicate",
          message: "A user with this email already exists",
          args: %{"field" => "email"},
          index: index
        )
      ]
    }
  end
end
