require "test_helper"
require "message_packer"

class MessagePackerTest < ActiveSupport::TestCase
  test "dumps and loads raw data when below threshold" do
    data = { "hello" => "world" }
    packed = MessagePacker::WithCompression.dump(data, compression_threshold: 100)
    assert_equal 0, packed.bytes[0]

    loaded = MessagePacker::WithCompression.load(packed)
    assert_equal data, loaded
  end

  test "compresses with Zstd when above threshold" do
    data = { "a" => "a" * 100 }
    packed = MessagePacker::WithCompression.dump(data, compression_threshold: 10)
    assert_equal 1, packed.bytes[0]

    loaded = MessagePacker::WithCompression.load(packed)
    assert_equal data, loaded
  end

  test "reads and writes the format of EventStore's msgpacker (event_store/pkg/msgpacker/testdata)" do
    fixtures = Rails.root.join("../event_store/pkg/msgpacker/testdata")
    message = { "issue_ids" => [ 1, 300, 70000 ] }

    { "issue_ids.raw.msgpack" => 100.kilobytes, "issue_ids.zstd.msgpack" => 1 }.each do |name, threshold|
      fixture = fixtures.join(name).binread
      assert_equal message, MessagePacker::WithCompression.load(fixture), name

      packed = MessagePacker::WithCompression.dump(message, compression_threshold: threshold)
      assert_equal fixture.bytes.first, packed.bytes.first, "#{name}: the marker byte"
      assert_equal message, MessagePacker::WithCompression.load(packed), name
    end
  end

  test "respects Zstd levels" do
    data = { "a" => "a" * 1000 }
    packed = MessagePacker::WithCompression.dump(data, compression_threshold: 10, level: 1)
    loaded = MessagePacker::WithCompression.load(packed)
    assert_equal data, loaded
  end
end
