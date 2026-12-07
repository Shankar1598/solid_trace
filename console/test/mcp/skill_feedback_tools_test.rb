# frozen_string_literal: true

require "test_helper"

# Skill feedback: a member's agent sends a report with
# submit_skill_feedback, and every member of the Organization lists the
# reports and their counts with list_skill_feedback. No other Organization
# sees them.
class McpSkillFeedbackToolsTest < ActiveSupport::TestCase
  include McpTestHelper

  PR = "https://github.com/acme/shop/pull/271"
  SESSION = "9a848909-807b-4636-bd7f-f780ca11476a"
  TEXT = "The body said: scoped report. The reader needed: what a drill-down is. I added: a drill-down opens one row's report."

  setup do
    travel_to Time.utc(2026, 12, 7, 12, 0, 0)
    @acme = create(:organization, slug: "acme")
    @ann = create(:user, name: "Ann", email: "ann@acme.test")
    @bob = create(:user, name: "Bob", email: "bob@acme.test")
    create(:organization_user, organization: @acme, user: @ann, role: :member)
    create(:organization_user, organization: @acme, user: @bob, role: :admin)
  end

  # Submitting

  test "submit_skill_feedback stores the report as the member and answers it as a row of list_skill_feedback" do
    answer = submit(user: @ann, skill: "  open-pr ", pr: PR, agent_session: SESSION.upcase)

    assert_not answer.error?, answer.text
    feedback = @acme.skill_feedbacks.sole
    assert_equal [ "open-pr", "missing_context", "person", TEXT, PR, SESSION, @ann ],
      [ feedback.skill, feedback.kind, feedback.trigger, feedback.text, feedback.pr, feedback.agent_session_id, feedback.user ]
    assert_nil answer.link
    assert_equal call_tool(:list_skill_feedback, user: @ann).json["skill_feedback"].sole, answer.json["skill_feedback"]
    assert_equal({ "id" => feedback.id, "created_at" => "2026-12-07T12:00:00Z", "person" => { "id" => @ann.id, "name" => "Ann" },
                   "skill" => "open-pr", "kind" => "missing_context", "trigger" => "person", "text" => TEXT, "pr" => PR,
                   "agent_session" => SESSION, "agent_session_link" => "http://console.test/acme/agent_sessions/#{SESSION}" },
      answer.json["skill_feedback"])
  end

  test "submit_skill_feedback stores a report with no PR and no Agent session" do
    answer = submit(user: @ann, skill: "unknown", kind: "other", trigger: "agent", pr: " ")

    assert_not answer.error?, answer.text
    assert_equal [ nil, nil, nil ], answer.json["skill_feedback"].values_at("pr", "agent_session", "agent_session_link")
  end

  test "submit_skill_feedback refuses a blank skill or text, an unknown kind or trigger, a long text and an Agent session that is not a UUID" do
    refusals = {
      { skill: "  " } => "Skill can't be blank",
      { text: " \n " } => "Text can't be blank",
      { kind: "rude" } => "kind",
      { trigger: "bot" } => "trigger",
      { text: "x" * (SkillFeedback::TEXT_LENGTH + 1) } => "text",
      { skill: "s" * (SkillFeedback::SKILL_LENGTH + 1) } => "skill",
      { agent_session: "session-1" } => "Agent session must be an Agent session id (a UUID)",
    }
    refusals.each do |given, said|
      answer = submit(user: @ann, **given)

      assert answer.error?, given.inspect
      assert_match said, answer.text, given.inspect
    end
    assert_empty SkillFeedback.all
  end

  test "submit_skill_feedback refuses an Organization that is not the user's" do
    create(:organization, slug: "theirs")

    answer = submit(user: @ann, organization: "theirs")

    assert answer.error?
    assert_match "No Organization theirs among yours", answer.text
    assert_empty SkillFeedback.all
  end

  # Listing

  test "list_skill_feedback gives every member the reports, newest first, with counts by skill, kind and trigger" do
    submit(user: @ann, trigger: "person")
    travel 1.minute
    submit(user: @bob, trigger: "agent", kind: "unclear_word")
    travel 1.minute
    submit(user: @bob, trigger: "agent", skill: "code-review")

    answer = call_tool(:list_skill_feedback, user: @ann)

    assert_not answer.error?, answer.text
    assert_equal [ [ "code-review", "agent", "Bob" ], [ "open-pr", "agent", "Bob" ], [ "open-pr", "person", "Ann" ] ],
      answer.json["skill_feedback"].map { |row| [ row["skill"], row["trigger"], row.dig("person", "name") ] }
    assert_equal({ "skill" => { "open-pr" => 2, "code-review" => 1 }, "kind" => { "missing_context" => 2, "unclear_word" => 1 },
                   "trigger" => { "agent" => 2, "person" => 1 } }, answer.json["counts"])
    assert_equal false, answer.json["more"]
  end

  test "list_skill_feedback filters by skill, kind and trigger, and counts only what the filters select" do
    submit(user: @ann, trigger: "person")
    submit(user: @ann, trigger: "agent")
    submit(user: @ann, trigger: "agent", kind: "too_long")
    submit(user: @ann, trigger: "agent", skill: "code-review")

    answer = call_tool(:list_skill_feedback, user: @ann, skill: "open-pr", kind: "missing_context", trigger: "agent")

    assert_equal [ [ "open-pr", "missing_context", "agent" ] ], answer.json["skill_feedback"].map { |row| row.values_at("skill", "kind", "trigger") }
    assert_equal({ "skill" => { "open-pr" => 1 }, "kind" => { "missing_context" => 1 }, "trigger" => { "agent" => 1 } }, answer.json["counts"])
  end

  test "list_skill_feedback reads the last 30 days unless range or from and to say otherwise" do
    submit(user: @ann, skill: "old")
    travel 31.days
    submit(user: @ann, skill: "new")

    assert_equal [ "new" ], call_tool(:list_skill_feedback, user: @ann).json["skill_feedback"].pluck("skill")
    assert_equal [ "new", "old" ], call_tool(:list_skill_feedback, user: @ann, range: "40d").json["skill_feedback"].pluck("skill")
    assert_equal [ "old" ], call_tool(:list_skill_feedback, user: @ann, from: "2026-12-07T00:00:00Z", to: "2026-12-08T00:00:00Z")
      .json["skill_feedback"].pluck("skill")
  end

  test "list_skill_feedback keeps limit rows, and counts and says more for those it left out" do
    3.times { |i| submit(user: @ann, skill: "skill-#{i}") }

    answer = call_tool(:list_skill_feedback, user: @ann, limit: 2)

    assert_equal 2, answer.json["skill_feedback"].size
    assert_equal true, answer.json["more"]
    assert_equal 3, answer.json["counts"]["skill"].values.sum
  end

  test "a member of another Organization sees none of the reports" do
    submit(user: @ann)
    eve = create(:user, name: "Eve", email: "eve@other.test")
    create(:organization_user, organization: create(:organization, slug: "other"), user: eve)

    answer = call_tool(:list_skill_feedback, user: eve)

    assert_not answer.error?, answer.text
    assert_empty answer.json["skill_feedback"]
    assert_equal({ "skill" => {}, "kind" => {}, "trigger" => {} }, answer.json["counts"])
    assert call_tool(:list_skill_feedback, user: eve, organization: "acme").error?
  end

  test "a member who leaves keeps their reports, with their name" do
    submit(user: @ann)
    @acme.all_organization_users.find_by!(user: @ann).discard!

    assert_equal({ "id" => @ann.id, "name" => "Ann" }, call_tool(:list_skill_feedback, user: @bob).json["skill_feedback"].sole["person"])
  end

  test "the server's instructions name both tools" do
    assert_includes McpServer::INSTRUCTIONS, "submit_skill_feedback"
    assert_includes McpServer::INSTRUCTIONS, "list_skill_feedback"
  end

  private

  def submit(user:, **given)
    call_tool(:submit_skill_feedback, user: user, skill: "open-pr", kind: "missing_context", trigger: "person", text: TEXT, **given)
  end
end
