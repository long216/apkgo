import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { DayPicker } from "react-day-picker";
import { zhCN } from "react-day-picker/locale";
import "react-day-picker/style.css";

export type Schedule = { enabled: boolean; day?: Date; time: string };
export const emptySchedule: Schedule = { enabled: false, time: "09:00" };

export function releaseDate({ enabled, day, time }: Schedule) {
  if (!enabled || !day || !time) return undefined;
  const [hour, minute] = time.split(":").map(Number);
  const date = new Date(day.getFullYear(), day.getMonth(), day.getDate(), hour, minute);
  // Spring-forward transitions can skip a local hour.
  return date.getHours() === hour && date.getMinutes() === minute ? date : undefined;
}

export function scheduleIssue(schedule: Schedule) {
  if (!schedule.enabled) return "";
  if (!schedule.day) return "请选择上架日期";
  if (!schedule.time) return "请选择上架时间";
  const date = releaseDate(schedule);
  if (!date) return "此时间在本地时区不存在，请重新选择";
  return date.getTime() <= Date.now() ? "请选择未来的上架时间" : "";
}

const calendarGap = 6;
const viewportPadding = 12;
const dateFormat = new Intl.DateTimeFormat("zh-CN", {
  year: "numeric", month: "long", day: "numeric", weekday: "short",
});

export function ReleaseSchedule({ value, onChange, channelNotice }: {
  value: Schedule; onChange: (schedule: Schedule) => void; channelNotice: string;
}) {
  const [expanded, setExpanded] = useState(false);
  const [calendarOpen, setCalendarOpen] = useState(false);
  const [placement, setPlacement] = useState<{ above: boolean; maxHeight?: number }>({ above: false });
  const dateField = useRef<HTMLDivElement>(null);
  const calendar = useRef<HTMLDivElement>(null);
  const dateButton = useRef<HTMLButtonElement>(null);
  const update = (patch: Partial<Schedule>) => onChange({ ...value, ...patch });
  const problem = value.day && scheduleIssue(value);
  const showOptions = value.enabled && expanded;
  const today = new Date();
  today.setHours(0, 0, 0, 0);

  useEffect(() => {
    if (!calendarOpen) return;
    const closeOnOutsideClick = (event: PointerEvent) => {
      if (event.target instanceof Node && !dateField.current?.contains(event.target)) {
        setCalendarOpen(false);
      }
    };
    document.addEventListener("pointerdown", closeOnOutsideClick);
    return () => document.removeEventListener("pointerdown", closeOnOutsideClick);
  }, [calendarOpen]);

  useLayoutEffect(() => {
    if (!calendarOpen) return;
    const field = dateField.current;
    const popup = calendar.current;
    if (!field || !popup) return;

    const placeCalendar = () => {
      const { top, bottom } = field.getBoundingClientRect();
      const inset = viewportPadding + calendarGap;
      const aboveSpace = Math.max(0, Math.floor(top - inset));
      const belowSpace = Math.max(0, Math.floor(window.innerHeight - bottom - inset));
      const height = popup.scrollHeight + popup.offsetHeight - popup.clientHeight;
      const above = height > belowSpace && aboveSpace > belowSpace;
      const available = above ? aboveSpace : belowSpace;
      const maxHeight = height > available ? available : undefined;
      setPlacement(current => current.above === above && current.maxHeight === maxHeight
        ? current : { above, maxHeight });
    };

    placeCalendar();
    const frame = requestAnimationFrame(() => {
      popup.querySelector<HTMLButtonElement>(".rdp-day_button[tabindex='0']")?.focus({ preventScroll: true });
    });
    window.addEventListener("resize", placeCalendar);
    window.addEventListener("scroll", placeCalendar, { passive: true });
    return () => {
      cancelAnimationFrame(frame);
      window.removeEventListener("resize", placeCalendar);
      window.removeEventListener("scroll", placeCalendar);
    };
  }, [calendarOpen]);

  function closeCalendar() {
    setCalendarOpen(false);
    dateButton.current?.focus({ preventScroll: true });
  }

  return <section className="card release-schedule">
    <div className="schedule-header">
      <div>
        <h3 id="release-schedule-title">定时上架</h3>
        <p id="release-schedule-summary" className="schedule-summary">
          可为支持定时的商店设置上架时间。
          {channelNotice}
        </p>
      </div>
      <div className="schedule-actions">
        {value.enabled && <button type="button" className="schedule-disclosure"
          aria-label={showOptions ? "收起定时设置" : "展开定时设置"}
          aria-expanded={showOptions} aria-controls="release-schedule-options"
          onClick={() => {
            setCalendarOpen(false);
            setExpanded(open => !open);
          }} />}
        <button type="button" className="schedule-switch" role="switch" aria-checked={value.enabled}
          aria-labelledby="release-schedule-title" aria-describedby="release-schedule-summary"
          onClick={() => {
            const enabled = !value.enabled;
            setCalendarOpen(false);
            setExpanded(enabled);
            update({ enabled });
          }} />
      </div>
    </div>
    <div id="release-schedule-options" hidden={!showOptions}>
      {showOptions && <>
        <div className="schedule-fields">
          <div className="schedule-date-field" ref={dateField}
            onBlur={event => {
              if (event.relatedTarget && !event.currentTarget.contains(event.relatedTarget)) setCalendarOpen(false);
            }}
            onKeyDown={event => {
              if (event.key === "Escape" && calendarOpen) {
                event.preventDefault();
                closeCalendar();
              }
            }}>
            <label htmlFor="release-date">上架日期</label>
            <button id="release-date" type="button" className="schedule-date-trigger" ref={dateButton}
              aria-expanded={calendarOpen} aria-haspopup="dialog" aria-controls={calendarOpen ? "release-calendar" : undefined}
              onClick={() => setCalendarOpen(open => !open)}>
              <span>{value.day ? dateFormat.format(value.day) : "选择日期"}</span>
            </button>
            {calendarOpen && <div id="release-calendar" ref={calendar} role="dialog" aria-label="选择上架日期" className="schedule-calendar"
              data-placement={placement.above ? "above" : "below"}
              style={{ maxHeight: placement.maxHeight, "--calendar-gap": `${calendarGap}px` } as React.CSSProperties}>
              <DayPicker mode="single" required fixedWeeks navLayout="around" locale={zhCN} weekStartsOn={1} startMonth={today}
                defaultMonth={value.day || today} selected={value.day} disabled={{ before: today }}
                onSelect={day => { update({ day }); closeCalendar(); }} />
            </div>}
          </div>
          <div>
            <label htmlFor="release-time">上架时间 <small>本地</small></label>
            <input id="release-time" type="time" step={60} value={value.time}
              onChange={event => update({ time: event.target.value })} />
          </div>
        </div>
        {problem && <p className="error" role="alert">{problem}</p>}
      </>}
    </div>
  </section>;
}
