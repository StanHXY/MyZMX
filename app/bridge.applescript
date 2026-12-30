-- ZMXUI-BRIDGE: each argument is one step, fields split by ASCII 31
on splitText(s, d)
  set old to AppleScript's text item delimiters
  set AppleScript's text item delimiters to d
  set r to text items of s
  set AppleScript's text item delimiters to old
  return r
end splitText

on safe(v)
  try
    if v is missing value then return ""
    return v as text
  on error
    return ""
  end try
end safe

on termById(tid)
  tell application "Ghostty"
    repeat with t in terminals
      if (id of t) is tid then return contents of t
    end repeat
  end tell
  error "no pane " & tid
end termById

on lookup(u, uids, terms)
  repeat with i from 1 to count of uids
    if (item i of uids) is u then return item i of terms
  end repeat
  error "no pane " & u
end lookup

on config(input, quiet)
  tell application "Ghostty"
    set cfg to new surface configuration
    if input is not "" then set initial input of cfg to input & linefeed
    if quiet is "1" then set environment variables of cfg to {"ZMXUI_NO_AUTOSTART=1"}
  end tell
  return cfg
end config

on run argv
  set US to ASCII character 31
  set out to {}
  set uids to {}
  set terms to {}
  set theTab to missing value
  set wasFocused to missing value
  tell application "Ghostty"
    repeat with op in argv
      set f to my splitText(op as text, US)
      set k to item 1 of f
      if k is "tab" then
        repeat with w in windows
          repeat with tb in tabs of w
            repeat with t in terminals of tb
              if (tty of t) is (item 2 of f) then set theTab to contents of tb
            end repeat
          end repeat
        end repeat
        if theTab is missing value then error "couldn't find this pane in Ghostty"
        set wasFocused to focused terminal of theTab
        set end of out to "F" & US & (id of wasFocused)
        repeat with t in terminals of theTab
          set end of out to "T" & US & (id of t) & US & my safe(tty of t) & US & my safe(name of t) & US & my safe(working directory of t)
        end repeat
      else if k is "probe" then
        repeat with t in terminals of theTab
          repeat with d in {"left", "up"}
            focus t
            delay 0.03
            perform action ("goto_split:" & d) on t
            delay 0.03
            set end of out to "N" & US & (id of t) & US & d & US & (id of (focused terminal of theTab))
          end repeat
        end repeat
        if wasFocused is not missing value then focus wasFocused
      else if k is "bind" then
        set end of uids to item 2 of f
        set end of terms to my termById(item 3 of f)
      else if k is "split" then
        set src to my lookup(item 3 of f, uids, terms)
        set cfg to my config(item 5 of f, item 6 of f)
        set d to item 4 of f
        if d is "down" then
          set nt to split src direction down with configuration cfg
        else if d is "left" then
          set nt to split src direction left with configuration cfg
        else if d is "up" then
          set nt to split src direction up with configuration cfg
        else
          set nt to split src direction right with configuration cfg
        end if
        set end of uids to item 2 of f
        set end of terms to nt
      else if k is "newtab" then
        set cfg to my config(item 3 of f, item 4 of f)
        set nt to new tab in front window with configuration cfg
        try
          set t0 to focused terminal of nt
        on error
          set t0 to nt
        end try
        set end of uids to item 2 of f
        set end of terms to t0
      else if k is "close" then
        set t to my lookup(item 2 of f, uids, terms)
        repeat with i from 1 to count of uids
          if (item i of uids) is (item 2 of f) then set item i of uids to ""
        end repeat
        close t
      else if k is "act" then
        perform action (item 3 of f) on (my lookup(item 2 of f, uids, terms))
      else if k is "type" then
        set t to my lookup(item 2 of f, uids, terms)
        input text (item 3 of f) to t
        try
          send key "enter" to t
        on error
          input text return to t
        end try
      else if k is "wait" then
        delay (((item 2 of f) as integer) / 1000)
      else if k is "focus" then
        focus (my lookup(item 2 of f, uids, terms))
      else if k is "report" then
        repeat with i from 1 to count of uids
          if (item i of uids) is not "" then
            set t to item i of terms
            set end of out to "R" & US & (item i of uids) & US & (id of t) & US & my safe(tty of t)
          end if
        end repeat
      end if
    end repeat
  end tell
  set AppleScript's text item delimiters to linefeed
  return out as text
end run
