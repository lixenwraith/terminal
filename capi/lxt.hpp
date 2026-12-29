// lxt.hpp: lxt.h for C++20, a Terminal that owns its handle and its resize hook.
// Calls return lxt.h's results; nothing here throws.
#ifndef LXT_HPP
#define LXT_HPP

#include <algorithm>
#include <chrono>
#include <climits>
#include <cstddef>
#include <cstdint>
#include <functional>
#include <memory>
#include <optional>
#include <span>
#include <string_view>
#include <utility>

#include "lxt.h"

namespace lxt {

using Cell = lxt_cell;
using Extra = lxt_extra;
using Event = lxt_event;

// The text of a paste, of an error or of a guard lost
inline std::string_view text(const Event &e) { return e.text ? std::string_view(e.text, e.text_len) : std::string_view(); }

// The rune a cell draws for r
inline char32_t cell_rune(char32_t r) { return static_cast<char32_t>(lxt_cell_rune(static_cast<int32_t>(r))); }

// Terminal frees its handle, restoring the terminal, as it goes; one made with a
// mode out of range, or moved from, is not valid and its calls return LXT_EINVAL
class Terminal {
  public:
	using Resize = std::function<void(int cols, int rows)>;

	explicit Terminal(int color_mode = -1) : t_(lxt_new(color_mode)) {}
	~Terminal() { lxt_free(t_); }
	Terminal(const Terminal &) = delete;
	Terminal &operator=(const Terminal &) = delete;
	Terminal(Terminal &&o) noexcept : t_(std::exchange(o.t_, nullptr)), hook_(std::move(o.hook_)) {}
	Terminal &operator=(Terminal &&o) noexcept {
		if (this != &o) {
			lxt_free(t_);
			t_ = std::exchange(o.t_, nullptr);
			hook_ = std::move(o.hook_);
		}
		return *this;
	}

	bool valid() const { return t_ != nullptr; }
	lxt_terminal *get() const { return t_; }

	[[nodiscard]] int init() { return lxt_init(t_); }
	int fini() { return lxt_fini(t_); }
	std::string_view error() const { return lxt_error(t_); }
	[[nodiscard]] int size(int &cols, int &rows) const { return lxt_size(t_, &cols, &rows); }
	int color_mode() const { return lxt_color_mode(t_); }

	// cells holds the frame row-major, cols * rows of them at least
	int flush(std::span<const Cell> cells, int cols, int rows) {
		if (cols < 0 || rows < 0 || static_cast<std::size_t>(cols) * static_cast<std::size_t>(rows) > cells.size())
			return LXT_EINVAL;
		return lxt_flush(t_, cells.data(), cols, rows);
	}
	// extras holds one beside each cell, or is empty for a frame with none
	int flush_extras(std::span<const Cell> cells, std::span<const Extra> extras, int cols, int rows) {
		if (extras.empty())
			return flush(cells, cols, rows);
		if (cols < 0 || rows < 0 || static_cast<std::size_t>(cols) * static_cast<std::size_t>(rows) > std::min(cells.size(), extras.size()))
			return LXT_EINVAL;
		return lxt_flush_extras(t_, cells.data(), extras.data(), cols, rows);
	}
	// set_cluster and set_link are whether n names one now
	bool set_cluster(std::uint32_t n, std::string_view runes) { return lxt_set_cluster(t_, n, runes.data(), length(runes)) > 0; }
	bool set_link(std::uint32_t n, std::string_view uri) { return lxt_set_link(t_, n, uri.data(), length(uri)) > 0; }
	int sync() { return lxt_sync(t_); }
	int clear(std::uint32_t rgb) { return lxt_clear(t_, rgb); }
	int show_cursor(bool visible) { return lxt_show_cursor(t_, visible); }
	int move_cursor(int x, int y) { return lxt_move_cursor(t_, x, y); }
	int set_cursor_shape(int shape) { return lxt_set_cursor_shape(t_, shape); }
	int set_cursor_color(std::uint32_t rgb, bool on = true) { return lxt_set_cursor_color(t_, rgb, on); }
	int ask_colors(std::span<const int> which) {
		return lxt_ask_colors(t_, which.data(), which.size() > INT_MAX ? -1 : static_cast<int>(which.size()));
	}
	// color is none where the terminal has not answered for it
	std::optional<std::uint32_t> color(int which) const {
		std::uint32_t rgb = 0;
		return lxt_color(t_, which, &rgb) > 0 ? std::optional(rgb) : std::nullopt;
	}
	int set_title(std::string_view title) { return lxt_set_title(t_, title.data(), length(title)); }
	// copy is whether the text went, which is no word of its arrival
	bool copy(int selection, std::string_view text) { return lxt_copy(t_, selection, text.data(), length(text)) > 0; }
	int bell() { return lxt_bell(t_); }
	std::chrono::nanoseconds blocked() const { return std::chrono::nanoseconds(lxt_blocked_ns(t_)); }

	// poll waits for the first event as long as timeout, forever without one
	int poll(std::span<Event> out) { return lxt_poll(t_, out.data(), count(out), -1); }
	int poll(std::span<Event> out, std::chrono::nanoseconds timeout) {
		return lxt_poll(t_, out.data(), count(out), timeout.count() < 0 ? -1 : timeout.count());
	}
	int wake() { return lxt_wake(t_); }
	std::intptr_t ready() { return lxt_ready(t_); }

	// on_resize calls fn on a thread of the library's as the size changes; an
	// empty fn removes it, and the old one is gone once this returns
	int on_resize(Resize fn) {
		if (!fn) {
			int rc = lxt_on_resize(t_, nullptr, nullptr);
			if (rc == LXT_OK)
				hook_.reset();
			return rc;
		}
		auto next = std::make_unique<Resize>(std::move(fn));
		int rc = lxt_on_resize(t_, &Terminal::resized, next.get());
		if (rc == LXT_OK)
			hook_ = std::move(next);
		return rc;
	}

	int set_mouse(int mode) { return lxt_set_mouse(t_, mode); }
	int set_paste(bool on) { return lxt_set_paste(t_, on); }
	int set_focus(bool on) { return lxt_set_focus(t_, on); }
	int set_signals(bool on) { return lxt_set_signals(t_, on); }
	int set_key_report(int report, int allow) { return lxt_set_key_report(t_, report, allow); }
	int suspend() { return lxt_suspend(t_); }
	int guard(const char *path) { return lxt_guard(t_, path); }

  private:
	lxt_terminal *t_;
	std::unique_ptr<Resize> hook_;

	// length is -1, which no call takes, for a text past an int
	static int length(std::string_view s) { return s.size() > INT_MAX ? -1 : static_cast<int>(s.size()); }
	static int count(std::span<Event> out) { return out.size() > INT_MAX ? INT_MAX : static_cast<int>(out.size()); }

	// resized is the C hook: noexcept, so no exception unwinds into the library
	static void resized(void *ctx, int cols, int rows) noexcept { (*static_cast<Resize *>(ctx))(cols, rows); }
};

} // namespace lxt

#endif
