    satelle answer REQ ANSWER [--receipt R]       least role owner (a person): the OS user's person principal answers a forwarded request
                                                   from an interactive terminal; -actor cannot pose as someone
                                                   else. Refused when SATELLE_ITEM is set. A person action needs --receipt,
                                                   as does an answer whose act the request carries (satelle tui runs it)
                                                   A recovery request (rcv_<8>, satelle serve --recovery) is answered
                                                   approve on this host by the owner at a terminal, without the hub
