    satelle request close REQ --why REASON         least role orchestrator (or a person with role operator or owner)
                                                   closes an open request satelle raised (a factory-stopped alert, an
                                                   accept-main request and the like): request.closed records who closed
                                                   it and why, and it no longer waits on anyone. A request an agent or a
                                                   person raised is answered, not closed. The primary driver closes a
                                                   request satelle raised by itself once its condition no longer holds:
                                                   a factory-stopped request once hub commands succeed again, an
                                                   accept-main request once its candidate is cancelled or landed
