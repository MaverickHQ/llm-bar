# Included after project() by each ESP-IDF project here (device/, device/test_host/,
# device/tests/).
#
# Apple clang 21 (Command Line Tools 27.2, on this Mac since 2026-11-17) turns
# -Wuninitialized-const-pointer into an error in ESP-IDF v5.5.5's own mbedtls
# (x509_crt.c). Silence that one warning in ESP-IDF's mbedtls libraries only,
# on host builds, and only where the compiler knows it; our code keeps it.
idf_build_get_property(llmbar_target IDF_TARGET)
if(llmbar_target STREQUAL "linux")
  include(CheckCCompilerFlag)
  check_c_compiler_flag(-Wuninitialized-const-pointer LLMBAR_CC_HAS_UNINIT_CONST_PTR)
  if(LLMBAR_CC_HAS_UNINIT_CONST_PTR)
    foreach(lib mbedtls mbedx509 mbedcrypto)
      if(TARGET ${lib})
        target_compile_options(${lib} PRIVATE -Wno-uninitialized-const-pointer)
      endif()
    endforeach()
  endif()
endif()
