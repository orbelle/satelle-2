    satelle serve --drain                          ask the serve running for this factory (runtime serve.pid) to
                                                   drain: it starts no new work, keeps renewing live leases and
                                                   exits 0, releasing the driver lease, once its sessions, reviews
                                                   and train pass finish, joined or local (an
                                                   interrupt meanwhile hands over at once); with no serve running
                                                   it fails
