package main

import "golang.org/x/sys/windows"

// ready is a manual-reset event, set while events wait
type ready struct{ h windows.Handle }

func newReady() (*ready, error) {
	h, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return nil, err
	}
	return &ready{h}, nil
}

func (r *ready) fd() uintptr { return uintptr(r.h) }
func (r *ready) set()        { windows.SetEvent(r.h) }
func (r *ready) clear()      { windows.ResetEvent(r.h) }
func (r *ready) close()      { windows.CloseHandle(r.h) }
